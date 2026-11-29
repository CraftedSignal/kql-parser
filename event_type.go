package kql

// Inference accepts public/JSON metadata, independently of parser budgets.
// These separate fixed bounds prevent cycles, deep recursion and oversized
// metadata from turning a classification helper into an unbounded traversal.
const eventProofMaxItems = 4096
const eventProofMaxDepth = 64
const eventProofMaxBytes = 128 << 10
const eventProofConflict = "conflict"

type eventProofBudget struct{ items, bytes int }

func (b *eventProofBudget) take(items int, text ...string) bool {
	if items > b.items {
		return false
	}
	b.items -= items
	for _, s := range text {
		if len(s) > b.bytes {
			return false
		}
		b.bytes -= len(s)
	}
	return true
}

func eventTypeProof(result *ParseResult) string {
	if result == nil || len(result.Errors) > 0 || len(result.Warnings) > 0 || len(result.Conditions) == 0 || len(result.Conditions) > eventProofMaxItems || len(result.Joins) > 0 || len(result.Aggregations) > 0 || len(result.ComputedFields) > 0 || len(result.ComputedExpressions) > 0 || len(result.LetStatements) > 0 {
		return ""
	}
	b := &eventProofBudget{items: eventProofMaxItems, bytes: eventProofMaxBytes}
	for i := range result.Conditions {
		if !eventConditionBounded(&result.Conditions[i], b) {
			return ""
		}
	}
	if result.Dataflow == nil {
		// Without a verified filter-only chain, preserve only the unambiguous
		// historical singleton. Never guess Boolean or stage structure from a list.
		if len(result.Conditions) != 1 || len(result.Pipelines) > 0 || len(result.Commands) > 0 {
			return ""
		}
		c := &result.Conditions[0]
		if c.PipeStage != 0 || c.Pipeline != 0 || c.StageID != "" || c.InputScopeID != "" || c.FieldBinding != nil || c.LogicalOp != "" && c.LogicalOp != "AND" {
			return ""
		}
		if n := result.Expression; n != nil && (n.Operator != BooleanCondition || n.ConditionIndex != 0 || len(n.Children) != 0 || n.Scalar != nil || n.Search != nil) {
			return ""
		}
		return eventIDName(eventIDAtom(c))
	}
	stages, ok := eventFilterChain(result, b)
	if !ok || result.Expression == nil {
		return ""
	}
	for i := range result.Conditions {
		c := &result.Conditions[i]
		if !eventLeafScope(c.StageID, c.InputScopeID, c.PipeStage, c.Pipeline, stages) || c.FieldBinding == nil || c.FieldBinding.Kind != "input" || c.FieldBinding.BindingID != "" || c.FieldBinding.ScopeID != c.InputScopeID {
			return ""
		}
	}
	seen := make(map[*ConditionExpression]bool)
	used := make([]bool, len(result.Conditions))
	var visit func(*ConditionExpression, int) (string, bool)
	visit = func(n *ConditionExpression, depth int) (string, bool) {
		if n == nil || depth > eventProofMaxDepth || len(seen) >= eventProofMaxItems || seen[n] {
			return "", false
		}
		seen[n] = true
		switch n.Operator {
		case BooleanCondition:
			i := n.ConditionIndex
			if len(n.Children) != 0 || n.Scalar != nil || n.Search != nil || i < 0 || i >= len(used) || used[i] {
				return "", false
			}
			used[i] = true
			return eventIDAtom(&result.Conditions[i]), true
		case BooleanScalar:
			if len(n.Children) != 0 || n.Scalar == nil || n.Search != nil || n.ConditionIndex != 0 {
				return "", false
			}
			s := n.Scalar
			if !b.take(1, s.Text, s.StageID, s.InputScopeID) || !eventLeafScope(s.StageID, s.InputScopeID, s.PipeStage, s.Pipeline, stages) {
				return "", false
			}
			return "", true
		case BooleanSearch:
			if len(n.Children) != 0 || n.Search == nil || n.Scalar != nil || n.ConditionIndex != 0 {
				return "", false
			}
			s := n.Search
			if !b.take(1+len(s.TableSources), s.Text, s.Kind, s.Scope, s.StageID, s.InputScopeID) || !eventLeafScope(s.StageID, s.InputScopeID, s.PipeStage, s.Pipeline, stages) {
				return "", false
			}
			for _, source := range s.TableSources {
				if !b.take(0, source) {
					return "", false
				}
			}
			return "", true
		case BooleanAnd, BooleanOr:
			if n.ConditionIndex != 0 || len(n.Children) < 2 || len(n.Children) > eventProofMaxItems || n.Scalar != nil || n.Search != nil {
				return "", false
			}
			var proof string
			for i, child := range n.Children {
				next, valid := visit(child, depth+1)
				if !valid {
					return "", false
				}
				if i == 0 {
					proof = next
					continue
				}
				if n.Operator == BooleanOr {
					if proof != next || proof == eventProofConflict {
						proof = ""
					}
				} else if proof == eventProofConflict || next == eventProofConflict || proof != "" && next != "" && proof != next {
					proof = eventProofConflict
				} else if proof == "" {
					proof = next
				}
			}
			return proof, true
		default:
			return "", false
		}
	}
	proof, ok := visit(result.Expression, 0)
	if !ok {
		return ""
	}
	for _, u := range used {
		if !u {
			return ""
		}
	}
	return eventIDName(proof)
}

// Only a single unmodified input followed by WHERE/filter/search filters is proven.
// This intentionally excludes even harmless projections/aliases: a full lineage
// interpreter would need stronger guarantees than this categorical helper.
func eventFilterChain(r *ParseResult, b *eventProofBudget) (map[string]DataflowStage, bool) {
	f := r.Dataflow
	if !f.Complete || len(f.Diagnostics) > 0 || len(f.Bindings) > 0 || len(r.Pipelines) != 1 || len(f.Stages) == 0 || len(f.Stages) > eventProofMaxItems || len(f.Scopes) != len(f.Stages)+1 || !b.take(len(f.Stages)+len(f.Scopes), f.OutputScopeID) {
		return nil, false
	}
	p := r.Pipelines[0]
	if p.Parent != -1 || p.Operator != "" || !b.take(1, p.Source) {
		return nil, false
	}
	scopes := make(map[string]FieldScope, len(f.Scopes))
	for _, s := range f.Scopes {
		if s.ID == "" || s.Pipeline != 0 || len(s.BindingIDs) > 0 || len(s.RemovedFields) > 0 || !b.take(0, s.ID, s.ParentID, s.Mode, s.Source) {
			return nil, false
		}
		if _, exists := scopes[s.ID]; exists {
			return nil, false
		}
		scopes[s.ID] = s
	}
	first := f.Scopes[0]
	if first.Mode != "input" || first.ParentID != "" || first.Source != p.Source {
		return nil, false
	}
	previous := first.ID
	stages := make(map[string]DataflowStage, len(f.Stages))
	seenScopes := map[string]bool{previous: true}
	lastPipe := -1
	for _, s := range f.Stages {
		if s.ID == "" || s.Pipeline != 0 || s.PipeStage <= lastPipe || s.Effect != "filter" || !isKQLWhereCommand(s.Command) && s.Command != "search" || len(s.BindingIDs) > 0 || len(s.Inputs) != 1 || s.Inputs[0].QueryPath != "" || s.Inputs[0].ScopeID != previous || !b.take(0, s.ID, s.Command, s.Source, s.Effect, s.OutputScopeID, s.Inputs[0].ScopeID) {
			return nil, false
		}
		if _, exists := stages[s.ID]; exists {
			return nil, false
		}
		out, exists := scopes[s.OutputScopeID]
		if !exists || seenScopes[out.ID] || out.Mode != "inherit" || out.ParentID != previous {
			return nil, false
		}
		seenScopes[out.ID] = true
		stages[s.ID] = s
		previous = out.ID
		lastPipe = s.PipeStage
	}
	if f.OutputScopeID != previous || len(seenScopes) != len(scopes) {
		return nil, false
	}
	return stages, true
}
func eventLeafScope(stage, scope string, pipe, pipeline int, stages map[string]DataflowStage) bool {
	s, ok := stages[stage]
	return ok && pipeline == 0 && pipe == s.PipeStage && len(s.Inputs) == 1 && scope == s.Inputs[0].ScopeID
}
func eventConditionBounded(c *Condition, b *eventProofBudget) bool {
	if !b.take(1+len(c.Alternatives), c.Field, c.Operator, c.Value, c.ValueReference, c.LogicalOp, c.SourceField, c.StageID, c.InputScopeID) {
		return false
	}
	for _, v := range c.Alternatives {
		if !b.take(0, v) {
			return false
		}
	}
	binding := func(r *FieldBindingRef) bool { return r == nil || b.take(1, r.ScopeID, r.Kind, r.BindingID) }
	if !binding(c.FieldBinding) {
		return false
	}
	if c.RHS == nil {
		return true
	}
	if !b.take(1) {
		return false
	}
	type entry struct {
		o     *Operand
		depth int
	}
	stack := []entry{{c.RHS, 0}}
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		o := e.o
		if e.depth > eventProofMaxDepth || !b.take(0, o.Source, o.Value, o.Type, o.Binding, string(o.Kind)) || !binding(o.FieldBinding) || !b.take(len(o.Items)) {
			return false
		}
		switch o.Kind {
		case OperandString, OperandNumber, OperandBool, OperandNull, OperandField:
			if len(o.Items) != 0 {
				return false
			}
		case OperandList, OperandTyped:
		default:
			return false
		}
		for i := range o.Items {
			stack = append(stack, entry{&o.Items[i], e.depth + 1})
		}
	}
	return true
}
func eventIDAtom(c *Condition) string {
	// Kusto column identity is case-sensitive. A computed/aliased EventID is not
	// an input event ID, and RHS references/constructors are not proven literals.
	if c.Field != "EventID" || c.Negated || c.IsComputed || c.SourceField != "" || c.ValueReference != "" {
		return ""
	}
	switch c.Operator {
	case "==", "=~", "in", "in~":
	default:
		return ""
	}
	value := ""
	add := func(v string) bool {
		if eventIDName(v) == "" || value != "" && value != v {
			return false
		}
		value = v
		return true
	}
	literal := func(o *Operand) bool {
		return (o.Kind == OperandString || o.Kind == OperandNumber) && o.Type == "" && o.Binding == "" && o.FieldBinding == nil && len(o.Items) == 0 && add(o.Value)
	}
	if c.RHS == nil {
		if !add(c.Value) {
			return ""
		}
	} else if c.RHS.Kind == OperandList {
		// Equality OR-compaction uses a list payload plus aligned Alternatives;
		// a bare list is not a scalar equality operand.
		if c.Operator != "in" && c.Operator != "in~" && (len(c.Alternatives) == 0 || len(c.Alternatives) != len(c.RHS.Items)) {
			return ""
		}
		if len(c.RHS.Items) == 0 || c.RHS.Binding != "" || c.RHS.Type != "" || c.RHS.FieldBinding != nil {
			return ""
		}
		for i := range c.RHS.Items {
			if !literal(&c.RHS.Items[i]) {
				return ""
			}
		}
	} else if c.Operator == "in" || c.Operator == "in~" || !literal(c.RHS) {
		return ""
	}
	for _, v := range c.Alternatives {
		if !add(v) {
			return ""
		}
	}
	return value
}
func eventIDName(id string) string {
	switch id {
	case "4688", "4624", "4625":
		return "windows_" + id
	case "1", "3":
		return "sysmon_" + id
	default:
		return ""
	}
}
