package kql

func cloneBindingColumns(columns []BindingColumn, budget *parseBudget) []BindingColumn {
	budget.reserveMetadata(len(columns), 0)
	for _, c := range columns {
		budget.step()
		budget.reserveMetadataStrings(0, c.Name, c.Type)
	}
	return append([]BindingColumn(nil), columns...)
}
func cloneBindingDiagnostics(values []DataflowDiagnostic, budget *parseBudget) []DataflowDiagnostic {
	budget.reserveMetadata(len(values), 0)
	for _, d := range values {
		budget.step()
		budget.reserveMetadataStrings(0, d.Code, d.StageID, d.Message)
	}
	return append([]DataflowDiagnostic(nil), values...)
}
func cloneScopeReference(ref *ScopeReference, budget *parseBudget) *ScopeReference {
	if ref == nil {
		return nil
	}
	budget.step()
	budget.reserveMetadataStrings(1, ref.QueryPath, ref.ScopeID)
	c := *ref
	return &c
}
func cloneFormalOrdinal(ordinal *int, budget *parseBudget) *int {
	if ordinal == nil {
		return nil
	}
	budget.reserveMetadata(1, 0)
	c := *ordinal
	return &c
}
func semanticQueryBindingGraph(graph *QueryBindingGraph, budget *parseBudget) *SemanticQueryBindingGraph {
	budget.step()
	if graph == nil {
		return nil
	}
	budget.reserveMetadataStrings(1, graph.RootEnvironmentID)
	out := &SemanticQueryBindingGraph{Complete: graph.Complete, RootEnvironmentID: graph.RootEnvironmentID, Diagnostics: cloneBindingDiagnostics(graph.Diagnostics, budget)}
	budget.reserveMetadata(len(graph.Declarations)+len(graph.Environments)+len(graph.Invocations), 0)
	out.Declarations = make([]BindingDeclaration, 0, len(graph.Declarations))
	out.Environments = make([]BindingEnvironment, 0, len(graph.Environments))
	out.Invocations = make([]SemanticBindingInvocation, 0, len(graph.Invocations))
	for _, d := range graph.Declarations {
		budget.step()
		budget.input(d.Expression)
		budget.reserveMetadataStrings(0, d.ID, d.Name, d.Kind, d.Expression, d.EnvironmentID)
		c := d
		c.Formals = make([]BindingFormal, 0, len(d.Formals))
		budget.reserveMetadata(len(d.Formals), 0)
		for _, f := range d.Formals {
			budget.step()
			budget.reserveMetadataStrings(0, f.Name, f.Kind, f.Type, f.Default)
			cf := f
			cf.Columns = cloneBindingColumns(f.Columns, budget)
			c.Formals = append(c.Formals, cf)
		}
		out.Declarations = append(out.Declarations, c)
	}
	for _, e := range graph.Environments {
		budget.step()
		budget.reserveMetadataStrings(0, e.ID, e.ParentID, e.Name, e.DeclarationID, e.InvocationID)
		c := e
		c.FormalOrdinal = cloneFormalOrdinal(e.FormalOrdinal, budget)
		out.Environments = append(out.Environments, c)
	}
	for _, v := range graph.Invocations {
		budget.step()
		budget.reserveMetadataStrings(0, v.ID, v.ParentID, v.DeclarationID, v.EnvironmentID, v.Kind, v.PredicateResolution)
		c := SemanticBindingInvocation{PredicateResolution: v.PredicateResolution, ID: v.ID, ParentID: v.ParentID, DeclarationID: v.DeclarationID, EnvironmentID: v.EnvironmentID, Kind: v.Kind, SourceSpan: v.SourceSpan, BodySpan: v.BodySpan, Complete: v.Complete, Diagnostics: cloneBindingDiagnostics(v.Diagnostics, budget), Body: semanticFromExtraction(v.Body, budget)}
		budget.reserveMetadata(len(v.Arguments), 0)
		c.Arguments = make([]SemanticInvocationArgument, 0, len(v.Arguments))
		for _, a := range v.Arguments {
			budget.step()
			budget.input(a.Expression)
			budget.reserveMetadataStrings(0, a.Name, a.Kind, a.Origin, a.Expression, a.EnvironmentID)
			ca := SemanticInvocationArgument{Ordinal: a.Ordinal, Name: a.Name, Kind: a.Kind, Origin: a.Origin, Expression: a.Expression, EnvironmentID: a.EnvironmentID, Value: cloneOperand(a.Value, budget), Input: cloneScopeReference(a.Input, budget), Query: semanticFromExtraction(a.Query, budget)}
			if a.SourceSpan != nil {
				budget.reserveMetadata(1, 0)
				span := *a.SourceSpan
				ca.SourceSpan = &span
			}
			c.Arguments = append(c.Arguments, ca)
		}
		out.Invocations = append(out.Invocations, c)
	}
	return out
}
