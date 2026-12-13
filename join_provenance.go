package kql

import (
	"context"
	"sort"
	"strings"
)

// The exported classifier also accepts reconstructed metadata. Validate links
// independently of the native parser, with fixed bounds and no recursive walk.
type joinScopeProof struct {
	scopes   map[string]FieldScope
	bindings map[string]FieldBinding
	stages   map[string]DataflowStage
	flow     *QueryDataflow
	budget   *eventProofBudget
	decoder  *parseBudget
}

func newJoinScopeProof(flow *QueryDataflow, budget *eventProofBudget) *joinScopeProof {
	if flow == nil || !budget.take(len(flow.Scopes)+len(flow.Bindings)+len(flow.Stages), flow.OutputScopeID) {
		return nil
	}
	p := &joinScopeProof{scopes: map[string]FieldScope{}, bindings: map[string]FieldBinding{}, stages: map[string]DataflowStage{}, flow: flow, budget: budget}
	for _, s := range flow.Scopes {
		if !budget.take(len(s.BindingIDs)+len(s.RemovedFields), s.ID, s.ParentID, s.Mode, s.Source) || s.ID == "" || p.scopes[s.ID].ID != "" {
			return nil
		}
		switch s.Mode {
		case "input", "closed", "opaque":
		case "inherit":
			if s.ParentID == "" {
				return nil
			}
		default:
			return nil
		}
		for _, id := range s.BindingIDs {
			if !budget.take(0, id) {
				return nil
			}
		}
		for _, f := range s.RemovedFields {
			if !budget.take(0, f) {
				return nil
			}
		}
		p.scopes[s.ID] = s
	}
	if p.scopes[flow.OutputScopeID].ID == "" {
		return nil
	}
	outputs := map[string]string{}
	last := map[int]DataflowStage{}
	for _, s := range flow.Stages {
		if !budget.take(len(s.Inputs)+len(s.BindingIDs), s.ID, s.Command, s.Source, s.Effect, s.OutputScopeID) || s.ID == "" || p.stages[s.ID].ID != "" || p.scopes[s.OutputScopeID].ID == "" || p.scopes[s.OutputScopeID].Pipeline != s.Pipeline {
			return nil
		}
		for _, in := range s.Inputs {
			if !budget.take(0, in.QueryPath, in.ScopeID) || in.QueryPath == "" && p.scopes[in.ScopeID].ID == "" {
				return nil
			}
		}
		for _, id := range s.BindingIDs {
			if !budget.take(0, id) {
				return nil
			}
		}
		if outputs[s.OutputScopeID] != "" || len(s.Inputs) == 0 || s.Inputs[0].QueryPath != "" || p.scopes[s.OutputScopeID].ParentID != s.Inputs[0].ScopeID {
			return nil
		}
		if prior, ok := last[s.Pipeline]; ok {
			if s.PipeStage <= prior.PipeStage || s.Inputs[0].ScopeID != prior.OutputScopeID {
				return nil
			}
		}
		last[s.Pipeline] = s
		output := p.scopes[s.OutputScopeID]
		switch s.Effect {
		case "filter":
			if s.Command != "where" && s.Command != "filter" {
				return nil
			}
			if output.Mode != "inherit" || len(output.BindingIDs) > 0 || len(output.RemovedFields) > 0 {
				return nil
			}
		case "retain":
			if !isKQLRetainCommand(s.Command) && s.Command != "project-reorder" {
				return nil
			}
			if output.Mode != "inherit" || len(output.BindingIDs) > 0 || len(output.RemovedFields) > 0 {
				return nil
			}
		case "assign", "rename":
			if s.Effect == "assign" && s.Command != "extend" || s.Effect == "rename" && s.Command != "project-rename" {
				return nil
			}
			if s.Effect == "assign" && len(output.RemovedFields) > 0 || s.Effect == "rename" && len(output.RemovedFields) != len(s.BindingIDs) {
				return nil
			}
			if output.Mode != "inherit" {
				return nil
			}
		case "project":
			switch s.Command {
			case "project":
				if output.Mode != "closed" || len(output.RemovedFields) > 0 {
					return nil
				}
			case "project-away", "project-keep":
				if output.Mode != "inherit" || len(output.BindingIDs) > 0 {
					return nil
				}
			default:
				return nil
			}
			if output.Mode != "inherit" && output.Mode != "closed" {
				return nil
			}
		case "aggregate":
			if s.Command != "summarize" || len(output.RemovedFields) > 0 {
				return nil
			}
			if output.Mode != "closed" {
				return nil
			}
		case "opaque":
			if output.Mode != "opaque" || len(output.BindingIDs) > 0 || len(output.RemovedFields) > 0 {
				return nil
			}
		default:
			return nil
		}
		outputs[s.OutputScopeID] = s.ID
		p.stages[s.ID] = s
	}
	if final, ok := last[p.scopes[flow.OutputScopeID].Pipeline]; ok && final.OutputScopeID != flow.OutputScopeID {
		return nil
	}
	for _, b := range flow.Bindings {
		if !budget.take(0, b.ID, b.StageID, b.Field, b.Kind, b.Expression, b.InputScopeID) || b.ID == "" || b.Field == "" || p.bindings[b.ID].ID != "" {
			return nil
		}
		s, ok := p.stages[b.StageID]
		if !ok || p.scopes[b.InputScopeID].ID == "" || len(s.Inputs) == 0 || s.Inputs[0].QueryPath != "" || s.Inputs[0].ScopeID != b.InputScopeID || b.InputScopeID == s.OutputScopeID || b.Ordinal < 0 || b.Ordinal >= len(s.BindingIDs) || s.BindingIDs[b.Ordinal] != b.ID {
			return nil
		}
		switch s.Effect {
		case "assign":
			if b.Kind != "assignment" {
				return nil
			}
		case "rename":
			if b.Kind != "alias" {
				return nil
			}
		case "project":
			if b.Kind != "assignment" && b.Kind != "passthrough" {
				return nil
			}
		case "aggregate":
			if b.Kind != "aggregate" && b.Kind != "group" {
				return nil
			}
		default:
			return nil
		}
		p.bindings[b.ID] = b
	}
	for _, s := range flow.Stages {
		for _, id := range s.BindingIDs {
			if !budget.take(1) || p.bindings[id].StageID != s.ID {
				return nil
			}
		}
	}
	for _, stage := range flow.Stages {
		scope := p.scopes[stage.OutputScopeID]
		if stage.Effect == "rename" {
			for i, id := range stage.BindingIDs {
				source, ok := p.aliasSource(p.bindings[id].Expression)
				if !ok || source != scope.RemovedFields[i] {
					return nil
				}
			}
		}
		if stage.Effect != "aggregate" {
			if len(scope.BindingIDs) != len(stage.BindingIDs) {
				return nil
			}
			for i, id := range stage.BindingIDs {
				if !budget.take(1) || scope.BindingIDs[i] != id {
					return nil
				}
			}
		} else {
			// Aggregate naming may replace a historical output without removing
			// its binding descriptor. Every final exact name uses its last binding.
			final := map[string]string{}
			for _, id := range stage.BindingIDs {
				if !budget.take(1) {
					return nil
				}
				final[p.bindings[id].Field] = id
			}
			if len(scope.BindingIDs) != len(final) {
				return nil
			}
			for _, id := range scope.BindingIDs {
				if !budget.take(1) || final[p.bindings[id].Field] != id {
					return nil
				}
			}
		}
	}
	for _, s := range flow.Scopes {
		if s.Mode == "input" {
			if s.ParentID != "" || len(s.BindingIDs) > 0 || len(s.RemovedFields) > 0 || outputs[s.ID] != "" {
				return nil
			}
		} else if outputs[s.ID] == "" {
			return nil
		}
		if s.ParentID != "" && (p.scopes[s.ParentID].ID == "" || p.scopes[s.ParentID].Pipeline != s.Pipeline) {
			return nil
		}
		names := map[string]bool{}
		for _, id := range s.BindingIDs {
			b, ok := p.bindings[id]
			if !budget.take(1) || !ok || names[b.Field] || p.stages[b.StageID].OutputScopeID != s.ID {
				return nil
			}
			names[b.Field] = true
		}
		seen := map[string]bool{}
		for id := s.ID; id != ""; id = p.scopes[id].ParentID {
			if !budget.take(1) || seen[id] {
				return nil
			}
			seen[id] = true
		}
	}
	return p
}

// Decode only an alias identifier, never an arbitrary predicate. The private
// shared budget has no timer/goroutine and is debited from the proof's work.
func (p *joinScopeProof) aliasSource(text string) (value string, ok bool) {
	defer func() {
		if failure := recover(); failure != nil {
			// Expected private decoder limits leave proof unknown. Unexpected
			// failures must reach the enclosing parser recovery or classifier caller.
			if _, expected := failure.(budgetAbort); expected {
				value = ""
				ok = false
				return
			}
			panic(failure)
		}
	}()
	if !p.budget.take(1, text) {
		return "", false
	}
	if !strings.HasPrefix(text, "[") {
		return text, text != ""
	}
	if p.decoder == nil {
		p.decoder = &parseBudget{ctx: context.Background(), limits: defaultParseLimits()}
	}
	p.decoder.limits.maxWork = p.decoder.work + p.budget.items
	before := p.decoder.work
	value, ok = decodedColumnName(text, p.decoder)
	if !p.budget.take(p.decoder.work-before, value) {
		return "", false
	}
	return value, ok
}

// presence can prove a locally assigned column even over an open input;
// absence requires a closed scope or an explicit removal.
func (p *joinScopeProof) presence(id, field string) (present, known bool) {
	for id != "" {
		if !p.budget.take(1) {
			return false, false
		}
		s, ok := p.scopes[id]
		if !ok {
			return false, false
		}
		for _, bid := range s.BindingIDs {
			if !p.budget.take(1) {
				return false, false
			}
			if p.bindings[bid].Field == field {
				return true, true
			}
		}
		for _, f := range s.RemovedFields {
			if !p.budget.take(1) {
				return false, false
			}
			if f == field {
				return false, true
			}
		}
		switch s.Mode {
		case "closed":
			return false, true
		case "inherit":
			id = s.ParentID
		default:
			return false, false
		}
	}
	return false, false
}

// visible returns exact names only when the lineage terminates at a closed
// schema. Earlier opaque stages are harmless after an explicit finite project.
func (p *joinScopeProof) visible(scopeID string) (map[string]bool, bool) {
	names, masked := map[string]bool{}, map[string]bool{}
	for id := scopeID; id != ""; {
		if !p.budget.take(1) {
			return nil, false
		}
		s, ok := p.scopes[id]
		if !ok {
			return nil, false
		}
		for _, bid := range s.BindingIDs {
			if !p.budget.take(1) {
				return nil, false
			}
			f := p.bindings[bid].Field
			if !masked[f] {
				names[f] = true
				masked[f] = true
			}
		}
		for _, f := range s.RemovedFields {
			if !p.budget.take(1) {
				return nil, false
			}
			masked[f] = true
		}
		switch s.Mode {
		case "closed":
			return names, true
		case "inherit":
			id = s.ParentID
		default:
			return nil, false
		}
	}
	return nil, false
}

func joinSides(kind string) (left, right bool) {
	switch kind {
	case "inner", "innerunique", "leftouter", "rightouter", "fullouter":
		return true, true
	case "leftsemi", "leftanti", "anti", "leftantisemi":
		return true, false
	case "rightsemi", "rightanti", "rightantisemi":
		return false, true
	default:
		return false, false
	}
}

func exactJoinChildFields(result *ParseResult, budget *eventProofBudget) (map[string]bool, bool) {
	if result == nil || len(result.Errors) > 0 || result.Dataflow == nil || !result.Dataflow.Complete || len(result.Dataflow.Diagnostics) > 0 {
		return nil, false
	}
	p := newJoinScopeProof(result.Dataflow, budget)
	if p == nil {
		return nil, false
	}
	return p.visible(result.Dataflow.OutputScopeID)
}

func deriveExposedFields(subResult *ParseResult, kind string, budget *parseBudget) []string {
	_, right := joinSides(kind)
	if !right {
		return nil
	}
	names, ok := exactJoinChildFields(subResult, &eventProofBudget{items: 65536, bytes: 128 << 10})
	if !ok {
		return nil
	}
	budget.reserveMetadata(len(names), 0)
	for name := range names {
		budget.step()
		budget.reserveMetadataStrings(0, name)
	}
	fields := make([]string, 0, len(names))
	for name := range names {
		fields = append(fields, name)
	}
	sort.Strings(fields)
	return fields
}

func classifyJoinField(result *ParseResult, field string) FieldProvenance {
	if result == nil || len(result.Errors) > 0 || len(result.Joins) == 0 {
		return ProvenanceAmbiguous
	}
	budget := &eventProofBudget{items: 65536, bytes: 128 << 10}
	if !budget.take(1, field) {
		return ProvenanceAmbiguous
	}
	if !budget.take(len(result.Joins)) {
		return ProvenanceAmbiguous
	}
	// Join-key is a role in the ON clause, not an output-origin guarantee.
	for _, j := range result.Joins {
		for _, keys := range [][]string{j.JoinFields, j.LeftFields, j.RightFields} {
			if !budget.take(len(keys)) {
				return ProvenanceAmbiguous
			}
			for _, key := range keys {
				if !budget.take(0, key) {
					return ProvenanceAmbiguous
				}
				if key == field {
					return ProvenanceJoinKey
				}
			}
		}

	}
	if len(result.Joins) != 1 {
		return ProvenanceAmbiguous
	}
	p := newJoinScopeProof(result.Dataflow, budget)
	if p == nil {
		return ProvenanceAmbiguous
	}
	j := result.Joins[0]
	left, right := joinSides(j.Type)
	if !left && !right {
		return ProvenanceAmbiguous
	}
	var stage DataflowStage
	pipeline := p.scopes[p.flow.OutputScopeID].Pipeline
	for _, s := range p.flow.Stages {
		if !budget.take(1) {
			return ProvenanceAmbiguous
		}
		if s.Pipeline != pipeline {
			continue
		}
		if s.PipeStage == j.PipeStage && s.Command == "join" {
			if stage.ID != "" {
				return ProvenanceAmbiguous
			}
			stage = s
		}
		if s.PipeStage > j.PipeStage && s.Effect != "filter" && s.Effect != "retain" {
			return ProvenanceAmbiguous
		}
	}
	if stage.ID == "" || len(stage.Inputs) == 0 || stage.Inputs[0].QueryPath != "" {
		return ProvenanceAmbiguous
	}
	current := p.flow.OutputScopeID
	for current != stage.OutputScopeID {
		if !budget.take(1) {
			return ProvenanceAmbiguous
		}
		scope, ok := p.scopes[current]
		if !ok || scope.Mode != "inherit" || len(scope.BindingIDs) > 0 || len(scope.RemovedFields) > 0 {
			return ProvenanceAmbiguous
		}
		owner := DataflowStage{}
		for _, candidate := range p.flow.Stages {
			if !budget.take(1) {
				return ProvenanceAmbiguous
			}
			if candidate.OutputScopeID == current {
				owner = candidate
				break
			}
		}
		if owner.ID == "" || owner.PipeStage <= j.PipeStage || len(owner.Inputs) != 1 || owner.Inputs[0].QueryPath != "" || owner.Inputs[0].ScopeID != scope.ParentID || (owner.Effect != "filter" && owner.Effect != "retain") {
			return ProvenanceAmbiguous
		}
		current = scope.ParentID
	}
	leftPresent, leftKnown := p.presence(stage.Inputs[0].ScopeID, field)
	rightNames, rightKnown := exactJoinChildFields(j.Subsearch, budget)
	if !left {
		if rightKnown && rightNames[field] {
			return ProvenanceJoined
		}
		return ProvenanceAmbiguous
	}
	if !right {
		if leftKnown && leftPresent {
			return ProvenanceMain
		}
		return ProvenanceAmbiguous
	}
	if !leftKnown || !rightKnown {
		return ProvenanceAmbiguous
	}
	if leftPresent && !rightNames[field] {
		return ProvenanceMain
	}
	if rightNames[field] && !leftPresent {
		return ProvenanceJoined
	}
	return ProvenanceAmbiguous
}
