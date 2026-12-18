package kql

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/antlr4-go/antlr/v4"
)

type invocationDataflowIndex struct {
	root   *ParseResult
	paths  map[string]*ParseResult
	owners map[*ParseResult]string
	active map[*ParseResult]string
	budget *parseBudget
}

func (x *invocationDataflowIndex) resolve(current *ParseResult, path string) *ParseResult {
	x.budget.step()
	if path == "" {
		return current
	}
	if !strings.HasPrefix(path, "/") {
		path = strings.TrimSuffix(x.owners[current], "/") + "/" + path
	}
	r := x.paths[path]
	if r == nil {
		sourceAbort("unresolved query path")
	}
	return r
}
func (x *invocationDataflowIndex) scope(current *ParseResult, ref ScopeReference) (*ParseResult, FieldScope) {
	r := x.resolve(current, ref.QueryPath)
	if r.Dataflow != nil {
		for _, s := range r.Dataflow.Scopes {
			x.budget.step()
			if s.ID == ref.ScopeID {
				return r, s
			}
		}
	}
	sourceAbort("referenced field scope is missing")
	return nil, FieldScope{}
}
func validateInvocationDataflow(root *ParseResult, budget *parseBudget) *invocationDataflowIndex {
	x := &invocationDataflowIndex{root: root, paths: map[string]*ParseResult{}, owners: map[*ParseResult]string{}, active: map[*ParseResult]string{}, budget: budget}
	var add func(*ParseResult, string, string)
	add = func(r *ParseResult, path string, active string) {
		budget.step()
		if r == nil {
			return
		}
		if _, ok := x.owners[r]; ok {
			sourceAbort("reused mutable query result")
		}
		if path != "/" && r.BindingGraph != nil {
			sourceAbort("nested binding graph owner")
		}
		budget.reserveWork(1 + len(path))
		budget.reserveWork(1)
		x.paths[path] = r
		budget.reserveWork(1)
		x.owners[r] = path
		budget.reserveWork(1)
		x.active[r] = active
		for i, j := range r.Joins {
			budget.step()
			if j.Subsearch != nil {
				add(j.Subsearch, strings.TrimSuffix(path, "/")+fmt.Sprintf("/joins/%d", i), active)
			}
		}
	}
	add(root, "/", "")
	g := root.BindingGraph
	if g != nil && g.Complete && root.Dataflow == nil {
		sourceAbort("complete binding graph lacks root dataflow")
	}
	if g != nil {
		for i, v := range g.Invocations {
			budget.step()
			base := fmt.Sprintf("/binding_graph/invocations/%d", i)
			add(v.Body, base+"/body", v.ID)
			for j, a := range v.Arguments {
				budget.step()
				add(a.Query, fmt.Sprintf("%s/arguments/%d/query", base, j), v.ParentID)
			}
		}
	}
	if g != nil {
		validateBindingIdentities(g, x, budget)
	}
	edges := map[string][]string{}
	key := func(r *ParseResult, id string) string {
		budget.reserveWork(len(x.owners[r]) + 1 + len(id))
		return x.owners[r] + "#" + id
	}
	for _, r := range x.paths {
		budget.step()
		if r.Dataflow == nil {
			continue
		}
		for _, s := range r.Dataflow.Scopes {
			budget.step()
			k := key(r, s.ID)
			if s.ParentID != "" {
				budget.reserveWork(1)
				edges[k] = appendTemporary(edges[k], budget, key(r, s.ParentID))
			}
			if s.Mode == "reference" || s.Mode == "parameter" {
				if s.Target == nil {
					sourceAbort("rowset target is missing")
				}
			} else if s.Target != nil {
				sourceAbort("unexpected rowset target")
			}
			if s.Target != nil {
				target, ts := x.scope(r, *s.Target)
				budget.reserveWork(1)
				edges[k] = appendTemporary(edges[k], budget, key(target, ts.ID))
			}
		}
		for _, s := range r.Dataflow.Stages {
			budget.step()
			for _, ref := range s.Inputs {
				budget.step()
				target, ts := x.scope(r, ref)
				if ref.QueryPath != "" && ts.ID != target.Dataflow.OutputScopeID {
					sourceAbort("child stage input is not selected output")
				}
				budget.reserveWork(1)
				edges[key(r, s.OutputScopeID)] = appendTemporary(edges[key(r, s.OutputScopeID)], budget, key(target, ts.ID))
			}
		}
	}
	validateBindingDAG(edges, budget, "cyclic qualified scope lineage")
	return x
}
func validateBindingDAG(edges map[string][]string, budget *parseBudget, message string) {
	color := map[string]uint8{}
	var visit func(string)
	visit = func(id string) {
		budget.step()
		if color[id] == 1 {
			sourceAbort(message)
		}
		if color[id] == 2 {
			return
		}
		budget.reserveWork(1)
		color[id] = 1
		for _, p := range edges[id] {
			budget.step()
			visit(p)
		}
		budget.reserveWork(1)
		color[id] = 2
	}
	for id := range edges {
		budget.step()
		visit(id)
	}
}
func validateBindingIdentities(g *QueryBindingGraph, x *invocationDataflowIndex, budget *parseBudget) {
	declarations := map[string]BindingDeclaration{}
	envs := map[string]BindingEnvironment{}
	calls := map[string]BindingInvocation{}
	for _, d := range g.Declarations {
		budget.step()
		if d.ID == "" || declarations[d.ID].ID != "" || d.Kind != "function" && d.Kind != "let" {
			sourceAbort("invalid declaration identity")
		}
		budget.reserveWork(1)
		declarations[d.ID] = d
		for i, f := range d.Formals {
			budget.step()
			if f.Ordinal != i || f.Name == "" || f.Kind != "scalar" && f.Kind != "tabular" {
				sourceAbort("invalid formal identity")
			}
		}
	}
	for _, e := range g.Environments {
		budget.step()
		if e.ID == "" || envs[e.ID].ID != "" {
			sourceAbort("invalid environment identity")
		}
		budget.reserveWork(1)
		envs[e.ID] = e
	}
	if envs[g.RootEnvironmentID].ID == "" {
		sourceAbort("missing root environment")
	}
	for _, v := range g.Invocations {
		budget.step()
		if v.ID == "" || calls[v.ID].ID != "" {
			sourceAbort("invalid invocation identity")
		}
		budget.reserveWork(1)
		calls[v.ID] = v
	}
	predicateLinks := map[string]string{}
	predicateOccurrences := map[string]string{}
	type searchRoleOwner struct {
		path, stage, input, text, environment string
		span                                  AuthoredSourceSpan
	}
	var searchRoles map[searchRoleOwner]map[AuthoredSourceSpan]antlr.Token
	for path, result := range x.paths {
		var visit func(*ConditionExpression)
		visit = func(node *ConditionExpression) {
			budget.step()
			if node == nil {
				return
			}
			stage, input, text, kind := "", "", "", "scalar"
			var links []ScalarTabularInput
			if scalar := node.Scalar; scalar != nil {
				stage, input, text, links = scalar.StageID, scalar.InputScopeID, scalar.Text, scalar.TabularInputs
			}
			if search := node.Search; search != nil {
				stage, input, text, links, kind = search.StageID, search.InputScopeID, search.Text, search.TabularInputs, "search"
			}
			if len(links) > 0 {
				var roles map[AuthoredSourceSpan]antlr.Token
				if search := node.Search; search != nil {
					if search.SourceSpan == nil {
						sourceAbort("missing containing search span")
					}
					owner := searchRoleOwner{path: path, stage: search.StageID, input: search.InputScopeID, text: search.Text, environment: search.EnvironmentID, span: *search.SourceSpan}
					var exists bool
					roles, exists = searchRoles[owner]
					if !exists {
						roles = nativeSearchBindingRoles(search.Text, budget)
						if searchRoles == nil {
							budget.reserveMetadata(1, 0)
							searchRoles = make(map[searchRoleOwner]map[AuthoredSourceSpan]antlr.Token)
						}
						budget.reserveMetadata(1, 0)
						searchRoles[owner] = roles
					}
				}
				budget.reserveWork(len(links))
				seen := map[string]bool{}
				for _, link := range links {
					budget.step()
					if seen[link.InvocationID] {
						sourceAbort("duplicate predicate occurrence link")
					}
					seen[link.InvocationID] = true
					inv, ok := calls[link.InvocationID]
					if !ok || link.OperandOrdinal != 0 || link.ColumnOrdinal != 0 || inv.Kind != "let" || inv.ParentID != x.active[result] || stage == "" || input == "" {
						sourceAbort("invalid scalar tabular input")
					}
					if link.Resolution != "lexical" && link.Resolution != "schema_dependent" || inv.PredicateResolution != link.Resolution {
						sourceAbort("invalid predicate binding resolution")
					}
					if link.Resolution == "lexical" && link.ColumnAlternative != nil {
						sourceAbort("lexical binding has alternative")
					}
					if link.Resolution == "schema_dependent" && (link.ColumnAlternative == nil || link.ColumnAlternative.ScopeID != input || link.ColumnAlternative.Kind != "unknown" || link.ColumnAlternative.BindingID != "" || link.ColumnAlternative.BindingQueryPath != "") {
						sourceAbort("invalid predicate column alternative")
					}
					if inv.Complete && (inv.Body == nil || inv.Body.Dataflow == nil || inv.Body.Dataflow.OutputScopeID == "") {
						sourceAbort("complete scalar tabular input lacks output")
					}
					if kind == "search" {
						validateSearchBindingOwner(node.Search, inv, result, envs, declarations, roles, budget)
					}
					budget.reserveWork(len(path) + len(stage) + len(text) + 3)
					owner := path + "#" + stage + "#" + text
					if kind == "search" {
						owner += fmt.Sprintf("#search:%d:%d", inv.SourceSpan.StartByte, inv.SourceSpan.EndByte)
						if prior := predicateOccurrences[owner]; prior != "" && prior != inv.ID {
							sourceAbort("search occurrence has multiple invocation owners")
						}
						if predicateOccurrences[owner] == "" {
							budget.reserveWork(1 + len(owner))
						}
						predicateOccurrences[owner] = inv.ID
					}
					if previous := predicateLinks[inv.ID]; previous != "" && previous != owner {
						sourceAbort("scalar tabular input reused across predicates")
					}
					predicateLinks[inv.ID] = owner
				}
			}
			for _, child := range node.Children {
				visit(child)
			}
		}
		visit(result.Expression)
		for _, fragment := range result.ExpressionFragments {
			visit(fragment)
		}
	}
	for _, inv := range g.Invocations {
		budget.step()
		if inv.PredicateResolution != "" {
			if inv.PredicateResolution != "lexical" && inv.PredicateResolution != "schema_dependent" || predicateLinks[inv.ID] == "" {
				sourceAbort("orphan predicate resolution")
			}
		}
	}
	allowedOwners := map[string]map[string]bool{}
	ownersFor := func(active string) map[string]bool {
		budget.step()
		if owners, ok := allowedOwners[active]; ok {
			return owners
		}
		owners := map[string]bool{}
		for id := active; id != "" && !owners[id]; id = calls[id].ParentID {
			budget.step()
			budget.reserveWork(1)
			owners[id] = true
			if calls[id].ID == "" {
				sourceAbort("active invocation owner is missing")
			}
		}
		budget.reserveWork(1)
		allowedOwners[active] = owners
		return owners
	}
	checkEnvironment := func(environment, active string) {
		owners := ownersFor(active)
		visited := map[string]bool{}
		for id := environment; id != "" && !visited[id]; id = envs[id].ParentID {
			budget.step()
			budget.reserveWork(1)
			visited[id] = true
			env := envs[id]
			if env.ID == "" {
				sourceAbort("lexical environment is missing")
			}
			if env.InvocationID != "" && !owners[env.InvocationID] {
				sourceAbort("lexical environment is outside active invocation ancestry")
			}
		}
	}
	envEdges := map[string][]string{}
	callEdges := map[string][]string{}
	for _, d := range g.Declarations {
		budget.step()
		if envs[d.EnvironmentID].ID == "" {
			sourceAbort("declaration environment is missing")
		}
	}
	for _, e := range g.Environments {
		budget.step()
		if e.ParentID != "" {
			if envs[e.ParentID].ID == "" {
				sourceAbort("environment parent is missing")
			}
			budget.reserveWork(1)
			envEdges[e.ID] = appendTemporary(envEdges[e.ID], budget, e.ParentID)
		}
		if e.DeclarationID != "" && declarations[e.DeclarationID].ID == "" {
			sourceAbort("environment declaration is missing")
		}
		if e.InvocationID != "" {
			v := calls[e.InvocationID]
			if v.ID == "" || e.DeclarationID != "" && v.DeclarationID != e.DeclarationID {
				sourceAbort("environment invocation is invalid")
			}
		}
		if e.FormalOrdinal != nil {
			d := declarations[e.DeclarationID]
			if *e.FormalOrdinal < 0 || *e.FormalOrdinal >= len(d.Formals) {
				sourceAbort("environment formal is invalid")
			}
		}
	}
	for _, v := range g.Invocations {
		budget.step()
		d := declarations[v.DeclarationID]
		if d.ID == "" || d.Kind != v.Kind || envs[v.EnvironmentID].ID == "" {
			sourceAbort("invocation owner is invalid")
		}
		if v.ParentID != "" {
			if calls[v.ParentID].ID == "" {
				sourceAbort("invocation parent is missing")
			}
			budget.reserveWork(1)
			callEdges[v.ID] = appendTemporary(callEdges[v.ID], budget, v.ParentID)
		}
		if v.Complete && (v.Body == nil || v.Body.Dataflow == nil || len(v.Arguments) != len(d.Formals)) {
			sourceAbort("complete invocation lacks body or arguments")
		}
		visitedEnvs := map[string]bool{}
		for envID := v.EnvironmentID; envID != "" && !visitedEnvs[envID]; envID = envs[envID].ParentID {
			budget.step()
			budget.reserveWork(1)
			visitedEnvs[envID] = true
			owner := envs[envID].InvocationID
			if owner != "" && owner != v.ID {
				budget.reserveWork(1)
				callEdges[v.ID] = appendTemporary(callEdges[v.ID], budget, owner)
			}
		}
		seen := map[int]bool{}
		for argumentIndex, a := range v.Arguments {
			budget.step()
			if a.Ordinal != argumentIndex || a.Ordinal < 0 || a.Ordinal >= len(d.Formals) || seen[a.Ordinal] {
				sourceAbort("invalid invocation argument ordinal")
			}
			budget.reserveWork(1)
			seen[a.Ordinal] = true
			f := d.Formals[a.Ordinal]
			if a.Name != f.Name || a.Kind != f.Kind || envs[a.EnvironmentID].ID == "" || a.Origin != "explicit" && a.Origin != "default" && a.Origin != "implicit" {
				sourceAbort("invalid invocation argument owner")
			}
			if a.Kind == "scalar" && (a.Input != nil || a.Query != nil) {
				sourceAbort("scalar argument has rowset")
			}
			if a.Kind == "tabular" && v.Complete && a.Input == nil {
				sourceAbort("tabular argument lacks input")
			}
			if a.Input != nil {
				owner := x.root
				if a.Query != nil {
					owner = a.Query
				}
				target, s := x.scope(owner, *a.Input)
				if a.Query != nil && (target != a.Query || s.ID != a.Query.Dataflow.OutputScopeID) {
					sourceAbort("argument query output mismatch")
				}
				if a.Origin == "implicit" && a.Query != nil {
					sourceAbort("implicit argument owns query")
				}
			}
		}
	}
	for _, v := range g.Invocations {
		budget.step()
		checkEnvironment(v.EnvironmentID, v.ID)
		for _, argument := range v.Arguments {
			budget.step()
			checkEnvironment(argument.EnvironmentID, v.ParentID)
		}
	}
	for _, r := range x.paths {
		budget.step()
		var checkExpression func(*ConditionExpression)
		checkExpression = func(e *ConditionExpression) {
			budget.step()
			if e == nil {
				return
			}
			if e.Scalar != nil && e.Scalar.EnvironmentID != "" {
				checkEnvironment(e.Scalar.EnvironmentID, x.active[r])
			}
			if e.Search != nil && e.Search.EnvironmentID != "" {
				checkEnvironment(e.Search.EnvironmentID, x.active[r])
			}
			for _, child := range e.Children {
				budget.step()
				checkExpression(child)
			}
		}
		checkExpression(r.Expression)
		for _, e := range r.ExpressionFragments {
			budget.step()
			checkExpression(e)
		}
		if r.Dataflow == nil {
			continue
		}
		for _, stage := range r.Dataflow.Stages {
			budget.step()
			if stage.InvocationID == "" {
				continue
			}
			v := calls[stage.InvocationID]
			if v.ID == "" || v.ParentID != x.active[r] || stage.Command != "invoke" || len(stage.Inputs) == 0 || stage.Inputs[0].QueryPath != "" {
				sourceAbort("invoke stage owner is invalid")
			}
			var output FieldScope
			for _, scope := range r.Dataflow.Scopes {
				budget.step()
				if scope.ID == stage.OutputScopeID {
					output = scope
					break
				}
			}
			failedOpaque := output.Mode == "opaque" && !v.Complete && !g.Complete && !r.Dataflow.Complete && len(v.Diagnostics) > 0 && output.Target == nil && output.InvocationID == ""
			if !failedOpaque && (output.Mode != "reference" || output.InvocationID != v.ID) {
				sourceAbort("invoke stage output is invalid")
			}
			for _, a := range v.Arguments {
				budget.step()
				if a.Origin == "implicit" {
					if a.Input == nil {
						sourceAbort("implicit input is missing")
					}
					ar, as := x.scope(r, *a.Input)
					if ar != r || as.ID != stage.Inputs[0].ScopeID || as.ID == stage.OutputScopeID {
						sourceAbort("implicit input is not pre-invoke scope")
					}
				}
			}
		}
		for _, s := range r.Dataflow.Scopes {
			budget.step()
			if s.InvocationID == "" {
				if s.Mode == "parameter" {
					sourceAbort("parameter invocation is missing")
				}
				continue
			}
			v := calls[s.InvocationID]
			if v.ID == "" {
				sourceAbort("scope invocation is missing")
			}
			if s.Mode == "reference" {
				if v.ParentID != x.active[r] {
					sourceAbort("call parent does not match evaluation owner")
				}
				if v.Body == nil || v.Body.Dataflow == nil || s.Target == nil || x.resolve(r, s.Target.QueryPath) != v.Body || s.Target.ScopeID != v.Body.Dataflow.OutputScopeID {
					sourceAbort("call output mismatch")
				}
			}
			if s.Mode == "parameter" {
				if s.FormalOrdinal == nil || *s.FormalOrdinal < 0 || *s.FormalOrdinal >= len(v.Arguments) {
					sourceAbort("parameter formal is missing")
				}
				a := v.Arguments[*s.FormalOrdinal]
				formal := declarations[v.DeclarationID].Formals[*s.FormalOrdinal]
				if formal.Kind != "tabular" || len(s.ParameterFields) != len(formal.Columns) {
					sourceAbort("parameter read schema mismatch")
				}
				for i, column := range formal.Columns {
					budget.step()
					if s.ParameterFields[i] != column {
						sourceAbort("parameter read schema mismatch")
					}
				}
				if a.Input == nil || s.Target == nil {
					sourceAbort("parameter actual missing")
				}
				ar, as := x.scope(x.root, *a.Input)
				sr, ss := x.scope(r, *s.Target)
				if ar != sr || as.ID != ss.ID {
					sourceAbort("parameter actual mismatch")
				}
				matched := ownersFor(x.active[r])[v.ID]
				if !matched {
					sourceAbort("parameter body owner mismatch")
				}
			}
		}
	}
	validateBindingDAG(envEdges, budget, "cyclic binding environment")
	validateBindingDAG(callEdges, budget, "cyclic invocation ownership")
}

// A qualified binding ID is meaningful only along the local read scope's
// carried lineage; a sibling query with the same local ID is never a fallback.
func (x *invocationDataflowIndex) bindingReachable(current *ParseResult, ref *FieldBindingRef) bool {
	target := x.resolve(current, ref.BindingQueryPath)
	seen := map[string]bool{}
	var visit func(*ParseResult, string) bool
	visit = func(r *ParseResult, id string) bool {
		x.budget.step()
		x.budget.reserveWork(len(x.owners[r]) + 1 + len(id))
		key := x.owners[r] + "#" + id
		if seen[key] {
			return false
		}
		x.budget.reserveWork(1)
		seen[key] = true
		if r.Dataflow == nil {
			return false
		}
		for _, s := range r.Dataflow.Scopes {
			x.budget.step()
			if s.ID != id {
				continue
			}
			if r == target {
				for _, b := range s.BindingIDs {
					x.budget.step()
					if b == ref.BindingID {
						return true
					}
				}
			}
			if s.ParentID != "" && visit(r, s.ParentID) {
				return true
			}
			if s.Target != nil {
				tr, ts := x.scope(r, *s.Target)
				if visit(tr, ts.ID) {
					return true
				}
			}
		}
		for _, s := range r.Dataflow.Stages {
			x.budget.step()
			if s.OutputScopeID == id {
				for _, input := range s.Inputs {
					x.budget.step()
					tr, ts := x.scope(r, input)
					if visit(tr, ts.ID) {
						return true
					}
				}
			}
		}
		return false
	}
	return visit(current, ref.ScopeID)
}

// Structural JSON validation checks retained anchors and graph ownership. Only
// authored construction authenticates them against the original whole query.
func validateSearchBindingOwner(search *SearchPredicate, inv BindingInvocation, result *ParseResult, envs map[string]BindingEnvironment, declarations map[string]BindingDeclaration, roles map[AuthoredSourceSpan]antlr.Token, budget *parseBudget) {
	span := search.SourceSpan
	if span == nil || span.StartByte < 0 || span.EndByte-span.StartByte != len(search.Text) || !utf8.ValidString(search.Text) || search.EnvironmentID == "" || envs[search.EnvironmentID].ID == "" {
		sourceAbort("invalid search predicate source owner")
	}
	lo, hi := inv.SourceSpan.StartByte-span.StartByte, inv.SourceSpan.EndByte-span.StartByte
	if lo < 0 || hi > len(search.Text) || lo >= hi || !utf8.ValidString(search.Text[:lo]) || !utf8.ValidString(search.Text[:hi]) {
		sourceAbort("search operand outside predicate")
	}
	token, valid := roles[AuthoredSourceSpan{StartByte: lo, EndByte: hi}]
	if !valid {
		sourceAbort("invalid authored search operand")
	}

	name := scalarBodyName(token, budget)
	decl := declarations[inv.DeclarationID]
	if decl.ID == "" || decl.Name != name || !decl.Tabular || decl.Kind != "let" {
		sourceAbort("search operand declaration mismatch")
	}
	visible := false
	for id := search.EnvironmentID; id != ""; {
		budget.step()
		env, ok := envs[id]
		if !ok {
			sourceAbort("invalid search environment")
		}
		if env.Name == name {
			visible = env.DeclarationID == decl.ID
			break
		}
		id = env.ParentID
	}
	if !visible {
		sourceAbort("search operand is not lexically visible")
	}
	stageOwned := false
	if result.Dataflow != nil {
		for _, stage := range result.Dataflow.Stages {
			budget.step()
			if stage.ID == search.StageID {
				stageOwned = stage.Command == "search" && len(stage.Inputs) == 1 && stage.Inputs[0].QueryPath == "" && stage.Inputs[0].ScopeID == search.InputScopeID && strings.Contains(stage.Source, search.Text)
				break
			}
		}
	}
	if !stageOwned {
		sourceAbort("search operand lacks original search input")
	}
}
