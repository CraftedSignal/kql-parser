package kql

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

// QueryDataflow records selected authored rowset stages and the field
// environment visible at each stage. It does not collect every source
// occurrence from unused or shadowed let RHSs or resolve runtime inputs. IDs
// are local to the containing parse result.
type QueryDataflow struct {
	Complete      bool                 `json:"complete"`
	OutputScopeID string               `json:"output_scope_id,omitempty"`
	Scopes        []FieldScope         `json:"scopes,omitempty"`
	Stages        []DataflowStage      `json:"stages,omitempty"`
	Bindings      []FieldBinding       `json:"bindings,omitempty"`
	Diagnostics   []DataflowDiagnostic `json:"diagnostics,omitempty"`
}

type FieldScope struct {
	SchemaUnknown   bool            `json:"schema_unknown,omitempty"`
	Target          *ScopeReference `json:"target,omitempty"`
	InvocationID    string          `json:"invocation_id,omitempty"`
	FormalOrdinal   *int            `json:"formal_ordinal,omitempty"`
	ParameterFields []BindingColumn `json:"parameter_fields,omitempty"`
	ID              string          `json:"id"`
	Pipeline        int             `json:"pipeline"`
	Mode            string          `json:"mode"`
	ParentID        string          `json:"parent_id,omitempty"`
	Source          string          `json:"source,omitempty"`
	SourceKind      string          `json:"source_kind,omitempty"` // "let" identifies a declaration-local dependency; "as" an unresolved lexical pipeline alias.
	BindingIDs      []string        `json:"binding_ids,omitempty"`
	RemovedFields   []string        `json:"removed_fields,omitempty"`
}

type ScopeReference struct {
	QueryPath string `json:"query_path,omitempty"`
	ScopeID   string `json:"scope_id"`
}

type DataflowStage struct {
	InvocationID    string           `json:"invocation_id,omitempty"`
	ID              string           `json:"id"`
	Pipeline        int              `json:"pipeline"`
	PipeStage       int              `json:"pipe_stage"`
	Command         string           `json:"command"`
	Source          string           `json:"source"`
	RowCountLiteral string           `json:"row_count_literal,omitempty"`
	Effect          string           `json:"effect"`
	Inputs          []ScopeReference `json:"inputs,omitempty"`
	OutputScopeID   string           `json:"output_scope_id"`
	BindingIDs      []string         `json:"binding_ids,omitempty"`
}

type FieldBinding struct {
	DeclaredType string `json:"declared_type,omitempty"`
	ID           string `json:"id"`
	StageID      string `json:"stage_id"`
	Ordinal      int    `json:"ordinal"`
	Field        string `json:"field"`
	Kind         string `json:"kind"`
	Expression   string `json:"expression"`
	InputScopeID string `json:"input_scope_id"`
}

type FieldBindingRef struct {
	BindingQueryPath string `json:"binding_query_path,omitempty"`
	ScopeID          string `json:"scope_id"`
	Kind             string `json:"kind"`
	BindingID        string `json:"binding_id,omitempty"`
}

type DataflowDiagnostic struct {
	Code    string `json:"code"`
	StageID string `json:"stage_id,omitempty"`
	Message string `json:"message"`
}

type dataflowOwnerFrame struct {
	OwnerID        int
	Pipeline       int
	InputScopeID   string
	CurrentScopeID string
	Selected       bool
	ExternalChild  bool
}

type dataflowOperatorInfo struct{ PipeStage, Pipeline int }

type kqlDataflowBuilder struct {
	aggregateOwners map[*AggregationItemContext]int
	flow            *QueryDataflow
	extractor       *conditionExtractor
	owners          *kqlSourceOwners
	budget          *parseBudget
	aliasInputs     map[int]bool
	opaqueInputs    map[int]bool
	current         map[int]string
	stageByPosition map[dataflowOperatorInfo]int
	stageBySearch   map[ISearchOperatorContext]int
	stageByOwner    map[int]int
	tombstones      map[int]bool
	ownerPipeline   map[int]int
	lastPipeStage   map[int]int
	bindingSources  map[string]string
}

func buildKQLDataflow(tree antlr.Tree, owners *kqlSourceOwners, extractor *conditionExtractor, budget *parseBudget) *QueryDataflow {
	budget.reserveMetadata(1, 0)
	b := &kqlDataflowBuilder{flow: &QueryDataflow{Complete: true}, extractor: extractor, owners: owners, budget: budget, current: make(map[int]string), opaqueInputs: make(map[int]bool), aliasInputs: make(map[int]bool), stageByPosition: make(map[dataflowOperatorInfo]int), stageBySearch: make(map[ISearchOperatorContext]int), stageByOwner: make(map[int]int), tombstones: make(map[int]bool), ownerPipeline: make(map[int]int), lastPipeStage: make(map[int]int), bindingSources: make(map[string]string)}
	if extractor.bindingContext != nil {
		budget.reserveWork(2)
		extractor.bindingContext.session.flows[extractor.bindingContext.path] = b.flow
		extractor.bindingContext.session.bindingSources[b.flow] = b.bindingSources
	}
	for pipeline := range extractor.sourceAliasPipelines {
		budget.step()
		budget.reserveMetadata(1, 0)
		b.aliasInputs[pipeline] = true
	}
	b.indexAggregationOwners()
	b.ownerPipeline[owners.source.SelectedOwnerID] = extractor.queryPipeline
	var walk func(antlr.Tree)
	walk = func(node antlr.Tree) {
		budget.step()
		if query, ok := node.(*TabularExpressionContext); ok {
			owner, mapped := owners.Queries[query]
			pipeline, local := extractor.dataflowPipelines[query]
			if mapped && local {
				b.ownerPipeline[owner] = pipeline
				if query.ImplicitInputOperators() != nil {
					legacy := extractor.pipelines[pipeline]
					stageIndex, found := b.stageByPosition[dataflowOperatorInfo{Pipeline: legacy.Parent, PipeStage: legacy.PipeStage}]
					if !found || len(b.flow.Stages[stageIndex].Inputs) == 0 {
						sourceAbort("implicit input lacks containing stage")
					}
					input := b.flow.Stages[stageIndex].Inputs[0].ScopeID
					b.current[pipeline] = b.scope(pipeline, "inherit", input, "", nil, nil)
				}
				if source := query.TabularSource(); source != nil && source.TableName() != nil && len(source.AllPostfixOperator()) == 0 && extractor.isAuthoredAsSource(source.TableName()) {
					budget.reserveMetadata(1, 0)
					b.aliasInputs[pipeline] = true
				}
				if query.TabularSource() != nil {
					b.bindingInput(query.TabularSource(), pipeline)
				}
				constructor := extractor.constructorSource(query.TabularSource())
				if constructor.supported {
					b.generateSource(constructor, pipeline)
				} else if constructor.command != "" {
					budget.reserveMetadata(1, 0)
					b.opaqueInputs[pipeline] = true
				}
			}
		}
		if union, ok := node.(*UnionTableContext); ok && union.TableName() != nil && len(union.AllPostfixOperator()) == 0 && b.bareBindingOperand(union.TableName()) {
			if pipeline, found := extractor.dataflowUnionTables[union]; found {
				b.bindingInput(union.TableName(), pipeline)
			}
		}
		if operator, ok := node.(*TabularOperatorContext); ok {
			b.operator(operator)
		}
		if search, ok := node.(*SearchOperatorContext); ok {
			if _, leading := search.GetParent().(*TabularSourceContext); leading {
				b.leadingSearch(search)
			}
		}
		for i := 0; i < node.GetChildCount(); i++ {
			child := node.GetChild(i)
			// A join child is separately returned under Joins and has its own graph.
			if operator, ok := node.(*JoinOperatorContext); ok && child == operator.TabularExpression() {
				continue
			}
			walk(child)
		}
		if source, ok := node.(*TabularSourceContext); ok && localSourceExpression(source) != nil && len(source.AllPostfixOperator()) == 0 {
			child, childOK := localSourceExpression(source).(*TabularExpressionContext)
			parent, parentOK := source.GetParent().(*TabularExpressionContext)
			if !childOK || !parentOK {
				sourceAbort("unresolved local source owner")
			}
			childPipeline, childOK := extractor.dataflowPipelines[child]
			parentPipeline, parentOK := extractor.dataflowPipelines[parent]
			if !childOK || !parentOK {
				sourceAbort("local source has no output scope")
			}
			childOutput, outputOK := b.current[childPipeline]
			if !outputOK && len(child.AllTabularOperator()) == 0 && child.TabularSource() != nil && child.TabularSource().SearchOperator() == nil {
				childOutput = b.inputScope(childPipeline)
				outputOK = true
			}
			if !outputOK && len(child.AllTabularOperator()) == 0 && child.TabularSource() != nil && child.TabularSource().SearchOperator() != nil {
				// A search used as a parenthesized scalar-subquery source has no
				// standalone stage owner in the outer authored pipeline. Preserve
				// its local output as opaque and incomplete instead of aborting the
				// containing query and discarding its source inventory.
				childOutput = b.scope(childPipeline, "opaque", "", "", nil, nil)
				b.flow.Complete = false
				b.budget.reserveMetadataStrings(0, "unsupported_stage_dataflow", "unrepresented search output schema")
				b.flow.Diagnostics = append(b.flow.Diagnostics, DataflowDiagnostic{Code: "unsupported_stage_dataflow", Message: "unrepresented search output schema"})
				outputOK = true
			}
			if !outputOK {
				sourceAbort("local source has no output scope")
			}
			b.current[parentPipeline] = childOutput
		}
		if query, ok := node.(*TabularExpressionContext); ok {
			if owner, found := owners.Queries[query]; found {
				if _, local := b.ownerPipeline[owner]; local {
					b.emitPriorTombstones(owner, owners.source.Occurrences[owner].Span.End+1)
				}
			}
		}
	}
	walk(tree)
	b.attachLocalUnionInputs()
	for _, occurrence := range owners.source.Occurrences {
		budget.step()
		if occurrence.Kind != "stage" {
			continue
		}
		if _, local := b.ownerPipeline[occurrence.OwnerID]; !local {
			continue
		}
		if _, found := b.stageByOwner[occurrence.ID]; !found {
			sourceAbort("authored stage lacks graph record")
		}
	}
	if selected, ok := b.current[extractor.queryPipeline]; ok {
		budget.reserveMetadataStrings(0, selected)
		b.flow.OutputScopeID = selected
	} else if extractor.queryPipeline >= 0 {
		selected := b.inputScope(extractor.queryPipeline)
		budget.reserveMetadataStrings(0, selected)
		b.flow.OutputScopeID = selected
	}
	for owner, index := range b.stageByOwner {
		budget.step()
		occurrence := owners.source.Occurrences[owner]
		if occurrence.Command == "partition" && occurrence.OwnerID == owners.source.SelectedOwnerID {
			if extractor.partitionStageIDs == nil {
				extractor.partitionStageIDs = make(map[int]string)
			}
			id := b.flow.Stages[index].ID
			budget.reserveMetadataStrings(1, id)
			extractor.partitionStageIDs[owner] = id
		}
		if occurrence.Command == "mv-apply" && occurrence.OwnerID == owners.source.SelectedOwnerID {
			if extractor.mvApplyStageIDs == nil {
				extractor.mvApplyStageIDs = make(map[int]string)
			}
			id := b.flow.Stages[index].ID
			budget.reserveMetadataStrings(1, id)
			extractor.mvApplyStageIDs[owner] = id
		}
	}
	b.annotate(extractor.conditions)
	b.annotateLeaves()
	b.attachPredicateBindingInputs()
	return b.flow
}

func localSourceExpression(source ITabularSourceContext) ITabularExpressionContext {
	if source.TabularExpression() != nil {
		return source.TabularExpression()
	}
	if source.MaterializeExpression() != nil {
		return source.MaterializeExpression().TabularExpression()
	}
	return nil
}

func (b *kqlDataflowBuilder) leadingSearch(ctx *SearchOperatorContext) {
	leaf := b.extractor.searchLeaves[ctx]
	if leaf == nil || leaf.Search == nil {
		return
	}
	info := dataflowOperatorInfo{PipeStage: leaf.Search.PipeStage, Pipeline: leaf.Search.Pipeline}
	occurrenceID, source, ok := b.owners.stageSource(ctx)
	if !ok {
		sourceAbort("leading search lacks authored occurrence")
	}
	occurrence := b.owners.source.Occurrences[occurrenceID]
	if index, exists := b.stageByOwner[occurrenceID]; exists {
		b.stageBySearch[ctx] = index
		b.stageByPosition[info] = index
		return
	}
	b.ownerPipeline[occurrence.OwnerID] = info.Pipeline
	b.emitPriorTombstones(occurrence.OwnerID, occurrence.Span.Start)
	input := b.inputScope(info.Pipeline)
	id := fmt.Sprintf("t%d", len(b.flow.Stages))
	b.budget.input(source)
	b.budget.reserveMetadataStrings(2, id, occurrence.Command, source, "opaque", input)
	// Search adds $table and applies schema-dependent project-smart output.
	// Preserve the predicate's input scope without inventing output bindings.
	stage := DataflowStage{ID: id, Pipeline: info.Pipeline, PipeStage: info.PipeStage, Command: occurrence.Command, Source: source, Effect: "opaque", Inputs: []ScopeReference{{ScopeID: input}}}
	b.diagnostic(&stage, "unsupported_stage_dataflow", "unrepresented search output schema")
	mode := "opaque"
	output := b.scope(info.Pipeline, mode, input, "", nil, nil)
	b.budget.reserveMetadataStrings(0, output)
	stage.OutputScopeID = output
	b.current[info.Pipeline] = stage.OutputScopeID
	b.stageByPosition[info] = len(b.flow.Stages)
	b.stageBySearch[ctx] = len(b.flow.Stages)
	b.stageByOwner[occurrenceID] = len(b.flow.Stages)
	b.flow.Stages = append(b.flow.Stages, stage)
	b.lastPipeStage[info.Pipeline] = info.PipeStage
}

func (b *kqlDataflowBuilder) attachLocalUnionInputs() {
	for stageIndex := range b.flow.Stages {
		b.budget.step()
		stage := &b.flow.Stages[stageIndex]
		if !strings.EqualFold(stage.Command, "union") {
			continue
		}
		for pipeline, legacy := range b.extractor.pipelines {
			b.budget.step()
			if legacy.Parent != stage.Pipeline || legacy.PipeStage != stage.PipeStage || legacy.Operator != "union" {
				continue
			}
			scope := b.inputScope(pipeline)
			b.budget.reserveMetadataStrings(1, scope)
			stage.Inputs = append(stage.Inputs, ScopeReference{ScopeID: scope})
		}
	}
}

func (b *kqlDataflowBuilder) inputScope(pipeline int) string {
	if id, ok := b.current[pipeline]; ok {
		return id
	}
	source := ""
	if pipeline >= 0 && pipeline < len(b.extractor.pipelines) {
		source = b.extractor.pipelines[pipeline].Source
	}
	if pipeline == b.extractor.queryPipeline && source == "DummyTable" {
		selected := b.owners.source.Occurrences[b.owners.source.SelectedOwnerID].Span
		authored := b.owners.source.Original[selected.Start:selected.End]
		if strings.HasPrefix(strings.TrimSpace(authored), "|") || isKQLLeadingOperator(authored, 0, len(authored)) {
			source = ""
		}
	}
	mode := "input"
	opaque := b.opaqueInputs[pipeline] || b.aliasInputs[pipeline]
	if !opaque && pipeline >= 0 && pipeline < len(b.extractor.pipelines) && b.extractor.pipelines[pipeline].Operator == "union" {
		if _, _, call := unqualifiedSourceCall(source, b.budget); call && qualifiedDataSource(source, nil, b.budget) == "" {
			opaque = true
		}
	}
	if !opaque && strings.ContainsAny(source, "[.") {
		_, opaque = indexedSource(source, b.budget)
		if !opaque && strings.Contains(source, ".") {
			_, opaque = dottedQuotedSource(source, b.budget)
		}
	}
	if !opaque && len(b.extractor.ambiguousLets) > 0 {
		opaque = b.extractor.ambiguousLets[sourceLetAlias(source, b.budget)]
	}
	if opaque {
		mode = "opaque"
		b.budget.reserveMetadataStrings(1, "unsupported_source_dataflow", "source columns or lineage are unrepresented")
		b.flow.Complete = false
		b.flow.Diagnostics = append(b.flow.Diagnostics, DataflowDiagnostic{Code: "unsupported_source_dataflow", Message: "source columns or lineage are unrepresented"})
	}
	id := b.scope(pipeline, mode, "", source, nil, nil)
	if b.aliasInputs[pipeline] {
		b.budget.reserveMetadataStrings(0, "as")
		b.flow.Scopes[len(b.flow.Scopes)-1].SourceKind = "as"
	}
	b.current[pipeline] = id
	return id
}

func (b *kqlDataflowBuilder) scope(pipeline int, mode, parent, source string, bindingIDs, removed []string) string {
	b.budget.step()
	b.budget.input(source)
	id := fmt.Sprintf("s%d", len(b.flow.Scopes))
	b.budget.reserveMetadataStrings(1+len(bindingIDs)+len(removed), id, mode, parent, source)
	for _, value := range bindingIDs {
		b.budget.reserveMetadataStrings(0, value)
	}
	for _, value := range removed {
		b.budget.reserveMetadataStrings(0, value)
	}
	b.flow.Scopes = append(b.flow.Scopes, FieldScope{ID: id, Pipeline: pipeline, Mode: mode, ParentID: parent, Source: source, BindingIDs: append([]string(nil), bindingIDs...), RemovedFields: append([]string(nil), removed...)})
	return id
}

func (b *kqlDataflowBuilder) addBinding(stage *DataflowStage, field, kind, expression, readScope string) string {
	b.budget.step()
	b.budget.input(expression)
	id := fmt.Sprintf("b%d", len(b.flow.Bindings))
	binding := FieldBinding{ID: id, StageID: stage.ID, Ordinal: len(stage.BindingIDs), Field: field, Kind: kind, Expression: expression, InputScopeID: readScope}
	b.budget.reserveMetadataStrings(2, id, stage.ID, field, kind, expression, readScope, id)
	b.flow.Bindings = append(b.flow.Bindings, binding)
	stage.BindingIDs = append(stage.BindingIDs, id)
	return id
}

func (b *kqlDataflowBuilder) addExpressionBinding(stage *DataflowStage, field, expression, readScope string, source IExpressionContext) {
	id := b.addBinding(stage, field, "assignment", expression, readScope)
	if source == nil || b.owners == nil {
		return
	}
	authored, ok := b.owners.authoredContext(source, b.budget)
	if !ok {
		return
	}
	quotedSource := firstQuotedColumnInExpressionText(authored, b.budget)
	if quotedSource == "" {
		return
	}
	// Retain the old first-reference ordering when the expression also has an
	// ordinary identifier before the quoted column. The quoted-source override
	// is needed only when lexical scanning cannot see the quoted operand.
	if first := earlierQuotedColumnField(authored, firstFieldInSelectorExpression(authored, b.budget), b.budget); first != quotedSource {
		return
	}
	b.budget.step()
	b.budget.reserveMetadataStrings(1, quotedSource)
	b.bindingSources[id] = quotedSource
}

func (b *kqlDataflowBuilder) authoredIdentifier(ctx antlr.ParserRuleContext) string {
	return b.extractor.authoredIdentifier(ctx)
}

func (b *kqlDataflowBuilder) diagnostic(stage *DataflowStage, code, message string) {
	b.budget.step()
	b.budget.reserveMetadataStrings(1, code, stage.ID, message)
	b.flow.Complete = false
	b.flow.Diagnostics = append(b.flow.Diagnostics, DataflowDiagnostic{Code: code, StageID: stage.ID, Message: message})
}

func (b *kqlDataflowBuilder) operator(ctx *TabularOperatorContext) {
	info, ok := b.extractor.dataflowOperators[ctx]
	if !ok {
		return
	}
	occurrenceID, source, ok := b.owners.stageSource(ctx)
	if !ok {
		sourceAbort("operator lacks authored occurrence")
	}
	occurrence := b.owners.source.Occurrences[occurrenceID]
	if index, exists := b.stageByOwner[occurrenceID]; exists {
		b.stageByPosition[info] = index
		return
	}
	b.ownerPipeline[occurrence.OwnerID] = info.Pipeline
	b.emitPriorTombstones(occurrence.OwnerID, occurrence.Span.Start)
	input := b.inputScope(info.Pipeline)
	b.budget.reserveMetadataStrings(1, input)
	stage := DataflowStage{ID: fmt.Sprintf("t%d", len(b.flow.Stages)), Pipeline: info.Pipeline, PipeStage: info.PipeStage, Command: occurrence.Command, Source: source, Inputs: []ScopeReference{{ScopeID: input}}}
	if b.invokeStage(ctx, stage, info, occurrenceID) {
		return
	}
	if take := ctx.TakeOperator(); take != nil {
		stage.RowCountLiteral = b.directRowCountLiteral(take.Expression())
	}
	if join := ctx.JoinOperator(); join != nil && join.TableName() != nil && b.bareBindingOperand(join.TableName()) {
		if scope, owned := b.resolveBindingInput(join.TableName(), info.Pipeline); owned {
			b.budget.reserveMetadataStrings(1, scope)
			stage.Inputs = append(stage.Inputs, ScopeReference{ScopeID: scope})
		}
	}
	if ctx.JoinOperator() != nil && ctx.JoinOperator().TabularExpression() != nil {
		for i := range b.extractor.joins {
			join := b.extractor.joins[i]
			if join.PipeStage != info.PipeStage {
				continue
			}
			if join.Subsearch == nil || join.Subsearch.Dataflow == nil || join.Subsearch.Dataflow.OutputScopeID == "" {
				sourceAbort("join child has no output scope")
			}
			path := "joins/" + strconv.Itoa(i)
			b.budget.reserveMetadataStrings(1, path, join.Subsearch.Dataflow.OutputScopeID)
			stage.Inputs = append(stage.Inputs, ScopeReference{QueryPath: path, ScopeID: join.Subsearch.Dataflow.OutputScopeID})
			break
		}
	}
	b.budget.input(source)
	// The bounded series planner below proves the original authored source,
	// including alternate ranges, rather than the normalized parser spelling.
	// Inserted steps and all unsupported series shapes still fail that proof.
	authoredSeries := ctx.MakeSeriesOperator() != nil && occurrence.Rewrite == "normalizeMakeSeries"
	if occurrence.Rewrite != "" && !authoredSeries {
		stage.Effect = "opaque"
		if occurrence.Rewrite == "normalizeSummarizeBy" || occurrence.Rewrite == "normalizeTopNested" || occurrence.Rewrite == "normalizePartitionOperator" {
			kept := b.extractor.aggregations[:0]
			keptContexts := b.extractor.aggregationContexts[:0]
			for i, aggregation := range b.extractor.aggregations {
				b.budget.step()
				owner := b.extractor.aggregationContexts[i]
				b.budget.step()
				if aggregation.PipeStage != info.PipeStage || aggregation.Pipeline != info.Pipeline {
					// Rewritten synthetic summaries are removed in place. Keep
					// the same typed-owner index aligned with that compaction.
					b.aggregateOwners[owner] = len(kept)
					kept = append(kept, aggregation)
					keptContexts = append(keptContexts, owner)
				} else {
					delete(b.aggregateOwners, owner)
				}
			}
			b.extractor.aggregations = kept
			b.extractor.aggregationContexts = keptContexts
		}
	}
	switch {
	case stage.Effect == "opaque":
	case b.extractor.emptyColumnStages[ctx]:
		stage.Effect = "opaque"
	case ctx.WhereOperator() != nil:
		stage.Effect = "filter"
	case ctx.SearchOperator() != nil:
		// Unlike WHERE, search generates $table and project-smart columns.
		stage.Effect = "opaque"
	case ctx.ExtendOperator() != nil || ctx.MvExpandOperator() != nil:
		stage.Effect = "assign"
	case ctx.ProjectOperator() != nil || ctx.DistinctOperator() != nil || ctx.MakeSeriesOperator() != nil:
		stage.Effect = "project"
	case ctx.ProjectRenameOperator() != nil:
		stage.Effect = "rename"
	case ctx.ProjectAwayOperator() != nil || ctx.ProjectKeepOperator() != nil:
		stage.Effect = "project"
	case ctx.ProjectReorderOperator() != nil:
		// Validated typed reorder preserves the field environment only.
		// Source retains its selectors/order; no wildcard expansion is claimed.
		stage.Effect = "retain"
	case ctx.SummarizeOperator() != nil:
		stage.Effect = "aggregate"
	case isKQLRetainCommand(stage.Command):
		stage.Effect = "retain"
	default:
		stage.Effect = "opaque"
	}
	b.budget.reserveMetadataStrings(1, stage.ID, stage.Command, stage.Source, stage.RowCountLiteral, stage.Effect)
	stageIndex := len(b.flow.Stages)
	firstBinding := len(b.flow.Bindings)
	// Keep the record address stable while collecting its bindings.
	b.flow.Stages = append(b.flow.Stages, stage)
	stage = b.flow.Stages[stageIndex]
	mode := "inherit"
	var removed []string
	var visibleBindings []string
	switch stage.Effect {
	case "assign":
		if ctx.MvExpandOperator() != nil {
			outputs, represented := b.planMVExpand(source, input)
			if !represented {
				stage.Effect = "opaque"
				break
			}
			b.publishExplicitOutputs(&stage, input, outputs)
			break
		}
		items := ctx.ExtendOperator().ExtendItemList()
		if items == nil {
			stage.Effect = "opaque"
			break
		}
		for _, item := range items.AllExtendItem() {
			b.budget.step()
			if item.ColumnName() == nil || item.Expression() == nil || unrepresentedTupleFunctionOutput(item.Expression(), b.budget) {
				stage.Effect = "opaque"
				break
			}
			expression, ok := b.owners.rhsSource(item)
			if !ok {
				expression, ok = b.owners.authoredContext(item.Expression(), b.budget)
			}
			if !ok {
				sourceAbort("extend RHS lacks authored occurrence")
			}
			field := b.authoredIdentifier(item.ColumnName())
			if output, represented := b.planExplicitOutput(field, expression, input, item.Expression(), true); represented {
				b.publishExplicitOutputs(&stage, input, []explicitOutput{output})
			} else {
				// Extend retains its existing assignment for unresolved roles. Only
				// positive scalar ownership may suppress a row-source attribution.
				b.addExpressionBinding(&stage, field, expression, input, item.Expression())
			}
		}
	case "project":
		if ctx.MakeSeriesOperator() != nil {
			outputs, represented := b.planMakeSeries(source, input)
			if !represented {
				stage.Effect = "opaque"
				break
			}
			mode = "closed"
			b.publishExplicitOutputs(&stage, input, outputs)
		} else if projection := ctx.ProjectOperator(); projection != nil {
			mode = "closed"
			if projection.ProjectItemList() == nil || b.projectHasUnaliasedIntegerLiteral(projection.ProjectItemList()) {
				stage.Effect = "opaque"
				break
			}
			var outputs []explicitOutput
			seen := map[string]bool{}
			for _, item := range projection.ProjectItemList().AllProjectItem() {
				b.budget.step()
				if item.Expression() == nil {
					stage.Effect = "opaque"
					break
				}
				expression, ok := b.owners.rhsSource(item)
				if !ok {
					expression, ok = b.owners.authoredContext(item.Expression(), b.budget)
				}
				if !ok {
					sourceAbort("project expression lacks authored source")
				}
				alias := item.ColumnName() != nil
				name := ""
				if alias {
					name = b.authoredIdentifier(item.ColumnName())
				} else {
					name = b.authoredIdentifier(item.Expression())
				}
				out, ok := b.planExplicitOutput(name, expression, input, item.Expression(), alias)
				if !ok || seen[out.field] {
					stage.Effect = "opaque"
					break
				}
				seen[out.field] = true
				outputs = appendTemporary(outputs, b.budget, out)
			}
			if stage.Effect != "opaque" {
				b.publishExplicitOutputs(&stage, input, outputs)
			}
		} else if distinct := ctx.DistinctOperator(); distinct != nil {
			columns := distinct.DistinctColumns()
			if columns == nil {
				stage.Effect = "opaque"
				break
			}
			if columns.STAR() != nil {
				stage.Effect = "retain"
				break
			}
			var outputs []explicitOutput
			seen := map[string]bool{}
			add := func(out explicitOutput, ok bool) bool {
				if !ok || seen[out.field] {
					return false
				}
				seen[out.field] = true
				outputs = appendTemporary(outputs, b.budget, out)
				return true
			}
			if list := columns.IdentifierOrWildcardList(); list != nil {
				selectors, wild, ok := b.projectionSelectors(list)
				if !ok {
					stage.Effect = "opaque"
					break
				}
				if wild && len(selectors) == 1 && selectors[0].prefix == "" && selectors[0].suffix == "" {
					stage.Effect = "retain"
					break
				}
				if wild {
					stage.Effect = "opaque"
					break
				}
				index := 0
				for _, child := range list.GetChildren() {
					var authored string
					var ok bool
					switch node := child.(type) {
					case IIdentifierOrWildcardContext:
						authored, ok = b.owners.authoredContext(node, b.budget)
					case antlr.TerminalNode:
						if node.GetSymbol().GetTokenType() != KQLParserQUOTED_IDENTIFIER {
							continue
						}
						authored, ok = b.owners.authoredToken(node.GetSymbol(), b.budget)
					default:
						continue
					}
					if !ok || index >= len(selectors) {
						stage.Effect = "opaque"
						break
					}
					out, valid := b.planExplicitOutput(selectors[index].exact, authored, input, nil, false)
					index++
					if !add(out, valid) {
						stage.Effect = "opaque"
						break
					}
				}
				if index != len(selectors) {
					stage.Effect = "opaque"
				}
			} else if list := columns.DistinctItemList(); list != nil {
				for _, item := range list.AllDistinctItem() {
					if item.Expression() == nil {
						stage.Effect = "opaque"
						break
					}
					expression, ok := b.owners.rhsSource(item)
					if !ok {
						expression, ok = b.owners.authoredContext(item.Expression(), b.budget)
					}
					if !ok {
						sourceAbort("distinct expression lacks authored source")
					}
					alias := item.ColumnName() != nil
					name := ""
					if alias {
						name = b.authoredIdentifier(item.ColumnName())
					}
					out, ok := b.planExplicitOutput(name, expression, input, item.Expression(), alias)
					if !add(out, ok) {
						stage.Effect = "opaque"
						break
					}
				}
			} else {
				stage.Effect = "opaque"
			}
			if stage.Effect != "opaque" {
				mode = "closed"
				b.publishExplicitOutputs(&stage, input, outputs)
			}
		} else if away := ctx.ProjectAwayOperator(); away != nil {
			var ok bool
			removed, ok = b.planProjectionSelectors(input, away.IdentifierOrWildcardList(), false)
			if !ok {
				stage.Effect = "opaque"
			}
		} else if keep := ctx.ProjectKeepOperator(); keep != nil {
			var ok bool
			removed, ok = b.planProjectionSelectors(input, keep.IdentifierOrWildcardList(), true)
			if !ok {
				stage.Effect = "opaque"
			}

		}
	case "rename":
		if ctx.ProjectRenameOperator().RenameList() == nil {
			stage.Effect = "opaque"
			break
		}
		seen := map[string]bool{}
		for _, item := range ctx.ProjectRenameOperator().RenameList().AllRenameItem() {
			ids := item.AllColumnName()
			if len(ids) != 2 {
				stage.Effect = "opaque"
				break
			}
			newName, oldName := b.authoredIdentifier(ids[0]), b.authoredIdentifier(ids[1])
			if seen[newName] || seen[oldName] || newName == oldName {
				stage.Effect = "opaque"
				break
			}
			// project-rename requires every source column to exist in its input.
			// A closed projection or an earlier removal can prove that it does not;
			// do not turn that invalid reference into a complete alias binding.
			if b.lookupValue(input, oldName).Kind == "absent" {
				stage.Effect = "opaque"
				break
			}
			seen[newName] = true
			seen[oldName] = true
			oldSource, ok := b.owners.authoredContext(ids[1], b.budget)
			if !ok {
				sourceAbort("rename source lacks authored span")
			}
			b.addBinding(&stage, newName, "alias", oldSource, input)
			removed = append(removed, oldName)
		}
	case "aggregate":
		mode = "closed"
		plan := b.planSummarizeNames(ctx.SummarizeOperator(), info)
		symbolic, symbolicIndex, groups := b.planWildcardGroup(ctx.SummarizeOperator(), info, input)
		if symbolic {
			mode = "opaque"
			candidate := &b.extractor.aggregations[symbolicIndex]
			b.budget.reserveMetadataStrings(0, stage.ID, input)
			candidate.StageID = stage.ID
			candidate.Result.Complete = true
			candidate.Result.SchemaUnknown = true
			candidate.Result.WildcardInputScopeID = input
			for _, group := range groups {
				id := b.addBinding(&stage, group.column, "group", group.expression, input)
				visibleBindings = appendTemporary(visibleBindings, b.budget, id)
			}
			break
		}
		if plan.status != summarizeRepresented {
			// Invalid duplicate declarations are diagnosed by Kusto. Preserve
			// legacy summaries and the existing conservative opaque-stage contract,
			// rather than inventing an output name or a new fatal parse policy.
			stage.Effect = "opaque"
			break
		}
		// Reserve every descriptor member and replacement name before commit.
		for flatIndex, metric := range plan.metrics {
			b.budget.step()
			candidate := &b.extractor.aggregations[metric.index]
			b.budget.reserveWork(len(metric.column))
			b.budget.reserveMetadataStrings(0, metric.column)
			if candidate.Result != nil && metric.member == 0 {
				count := 0
				for j := flatIndex; j < len(plan.metrics) && plan.metrics[j].index == metric.index; j++ {
					b.budget.step()
					count++
				}
				b.budget.reserveMetadata(count, 0)
				b.budget.reserveOutput(count)
				candidate.Result.Outputs = make([]AggregationOutput, count)
			}
		}
		b.budget.reserveWork(len(plan.metrics))
		memberIDs := make([]string, len(plan.metrics))
		for i, metric := range plan.metrics {
			b.budget.step()
			candidate := &b.extractor.aggregations[metric.index]
			bindingID := b.addBinding(&stage, metric.column, "aggregate", metric.expression, input)
			memberIDs[i] = bindingID
			b.budget.reserveMetadataStrings(0, stage.ID, bindingID)
			candidate.StageID = stage.ID
			if candidate.Result != nil {
				b.budget.reserveMetadataStrings(0, metric.column, bindingID)
				candidate.Result.Outputs[metric.member] = AggregationOutput{Ordinal: metric.member, Column: metric.column, BindingID: bindingID}
				candidate.Result.Complete = true
				if len(candidate.Result.Outputs) == 1 {
					candidate.Column = metric.column
					candidate.BindingID = bindingID
				} else {
					candidate.Column = ""
					candidate.BindingID = ""
				}
			} else {
				candidate.Column = metric.column
				candidate.BindingID = bindingID
			}
		}
		for _, index := range plan.visible {
			b.budget.step()
			visibleBindings = appendTemporary(visibleBindings, b.budget, memberIDs[index])
		}

		for _, group := range plan.groups {
			b.budget.step()
			id := b.addBinding(&stage, group.column, "group", group.expression, input)
			visibleBindings = appendTemporary(visibleBindings, b.budget, id)
		}
	}
	if stage.Effect == "opaque" {
		for i := range b.extractor.aggregations {
			b.budget.step()
			candidate := &b.extractor.aggregations[i]
			owner := b.extractor.aggregationContexts[i]
			if ctx.SummarizeOperator() != nil && owner.GetParent() == ctx.SummarizeOperator().AggregationList() {
				candidate.StageID = ""
				candidate.BindingID = ""
				if candidate.Result != nil {
					candidate.Result.Complete = false
					candidate.Result.Outputs = nil
				}
			}
		}

		mode = "opaque"
		stage.BindingIDs = nil
		// A partially processed rename or projection is not a proven output.
		// Roll removals back with bindings before publishing the opaque scope.
		removed = nil
		for _, binding := range b.flow.Bindings[firstBinding:] {
			b.budget.step()
			delete(b.bindingSources, binding.ID)
		}
		b.flow.Bindings = b.flow.Bindings[:firstBinding]
		b.diagnostic(&stage, "unsupported_stage_dataflow", "unrepresented "+stage.Command+" output")
	} else if stage.Effect == "project" && mode == "closed" || stage.Effect == "aggregate" && mode != "opaque" {
		mode = "closed"
	}
	scopeBindings := stage.BindingIDs
	if stage.Effect == "aggregate" {
		scopeBindings = visibleBindings
	}
	output := b.scope(info.Pipeline, mode, input, "", scopeBindings, removed)
	if stage.Effect == "aggregate" && mode == "opaque" {
		b.flow.Scopes[len(b.flow.Scopes)-1].SchemaUnknown = true
	}
	b.budget.reserveMetadataStrings(0, output)
	stage.OutputScopeID = output
	b.current[info.Pipeline] = output
	b.flow.Stages[stageIndex] = stage
	b.stageByPosition[info] = stageIndex
	b.stageByOwner[occurrenceID] = stageIndex
	b.lastPipeStage[info.Pipeline] = info.PipeStage
}

// directRowCountLiteral retains only the spelling of a native direct unsigned
// integer atom. Descend through the typed scalar wrappers only when they have
// exactly one non-terminal child; operators, parentheses and recovery terminals
// therefore make the source fact unavailable.
func (b *kqlDataflowBuilder) directRowCountLiteral(expression IExpressionContext) string {
	var tree antlr.Tree = expression
	for tree != nil {
		b.budget.step()
		if literal, ok := tree.(ILiteralContext); ok {
			token := literal.INT_NUMBER()
			if token == nil {
				return ""
			}
			text := token.GetText()
			if text == "" {
				return ""
			}
			for i := 0; i < len(text); i++ {
				b.budget.step()
				if text[i] < '0' || text[i] > '9' {
					return ""
				}
			}
			return text
		}
		// The shared scalar descent helper permits parentheses for other
		// consumers. A row-count literal has a narrower direct-atom contract.
		for i := 0; i < tree.GetChildCount(); i++ {
			b.budget.step()
			if _, ok := tree.GetChild(i).(antlr.TerminalNode); ok {
				return ""
			}
		}
		tree = kqlTransparentScalarChild(tree, b.budget)
	}
	return ""
}

// A standalone integer literal has a generated output name, not a passthrough
// numeric field identity. Inspect the whole project before retaining bindings;
// explicit aliases and quoted numeric references keep their existing paths.
func (b *kqlDataflowBuilder) projectHasUnaliasedIntegerLiteral(list IProjectItemListContext) bool {
	for _, child := range list.GetChildren() {
		b.budget.step()
		item, ok := child.(IProjectItemContext)
		if !ok || item.ColumnName() != nil {
			continue
		}
		if b.standaloneIntegerLiteral(item.Expression()) {
			return true
		}
	}
	return false
}

// summarizeHasUnaliasedIntegerGroup inspects all BY items before any metric
// or group binding is published. Literal spellings are not output names.
func (b *kqlDataflowBuilder) summarizeHasUnaliasedIntegerGroup(list IGroupByListContext) bool {
	if list == nil {
		return false
	}
	for _, child := range list.GetChildren() {
		b.budget.step()
		item, ok := child.(IGroupByItemContext)
		if !ok || item.ColumnName() != nil {
			continue
		}
		if b.standaloneIntegerLiteral(item.Expression()) {
			return true
		}
	}
	return false
}

// standaloneIntegerLiteral follows only transparent typed scalar wrappers.
// Quoted identifiers, operators and function calls do not become literals.
func (b *kqlDataflowBuilder) standaloneIntegerLiteral(tree antlr.Tree) bool {
	for tree != nil {
		b.budget.step()
		if literal, ok := tree.(ILiteralContext); ok {
			return literal.INT_NUMBER() != nil
		}
		tree = kqlTransparentScalarChild(tree, b.budget)
	}
	return false
}

// unrepresentedSummarizeOutputs inspects the whole stage before publishing any
// finite bindings. Row-returning functions and unrepresented default output names
// are outside this graph's single-column aggregation contract. Legacy summaries
// remain available without claiming a binding for these opaque stages.
func (b *kqlDataflowBuilder) unrepresentedSummarizeOutputs(list IAggregationListContext) bool {
	for _, child := range list.GetChildren() {
		b.budget.step()
		item, ok := child.(IAggregationItemContext)
		if !ok || item.AggregationFunction() == nil {
			continue
		}
		if resultAggregate(item, b.budget) {
			continue
		} // dedicated complete member planning
		call := item.AggregationFunction().FunctionCall()
		if call == nil || call.Identifier() == nil || call.Identifier().IDENTIFIER() == nil {
			continue
		}
		token := call.Identifier().IDENTIFIER().GetSymbol()
		// The grammar's regular identifier is ASCII. Reserve its text owner/scan
		// before materialization; function recognition is deliberately case-sensitive.
		b.budget.reserveWork(token.GetStop() - token.GetStart() + 1)
		name := token.GetText()
		if name == "take_any" {
			if _, valid := takeAnySingleArgument(call.ArgumentList(), b.budget); !valid {
				return true
			}
			if item.ColumnName() != nil {
				continue
			} // outer declaration owns the result name
		}
		if item.ColumnName() == nil {
			if _, _, handled, known := b.extractor.documentedAggregateOutput(call, b.budget); handled {
				if !known {
					return true
				}
				continue
			}
		}
		if name == "make_bag" {
			if item.ColumnName() == nil {
				if !b.extractor.makeBagDirectOutput(call, b.budget) {
					return true
				}
			}
			continue
		}
		switch name {
		case "arg_max", "argmax", "arg_min", "argmin", "take_any", "any",
			"percentiles", "percentilesw", "percentile", "percentiles_array",
			"percentilew", "percentilesw_array":
		default:
			continue
		}
		list := call.ArgumentList()
		if list == nil {
			continue
		}
		count, star := 0, false
		positional := true
		for _, child := range list.GetChildren() {
			b.budget.step()
			argument, ok := child.(IArgumentContext)
			if !ok {
				continue
			}
			if argument.ASSIGN() != nil {
				positional = false
				break
			}
			count++
			star = star || b.standaloneAggregateWildcard(argument)
		}
		if !positional {
			continue
		}
		switch name {
		case "arg_max", "argmax", "arg_min", "argmin":
			if count >= 2 {
				return true
			}
		case "take_any", "any":
			if count > 1 || count == 1 && (star || name == "take_any" && item.ColumnName() == nil) {
				return true
			}
		case "percentiles":
			if count >= 3 || count == 2 && item.ColumnName() == nil {
				return true
			}
		case "percentilesw":
			if count >= 4 || count == 3 && item.ColumnName() == nil {
				return true
			}
		case "percentile":
			if count == 2 && item.ColumnName() == nil {
				return true
			}
		case "percentiles_array":
			if count >= 2 && item.ColumnName() == nil {
				return true
			}
		case "percentilew":
			if count == 3 && item.ColumnName() == nil {
				return true
			}
		case "percentilesw_array":
			if count >= 3 && item.ColumnName() == nil {
				return true
			}
		}
	}
	return false
}

// A wildcard can use the argument alternative or a chain of expression
// wrappers ending in primaryExpression.STAR. Operators, strings, calls and
// parenthesized expressions are not that standalone grammar alternative.
func (b *kqlDataflowBuilder) standaloneAggregateWildcard(argument IArgumentContext) bool {
	return standaloneAggregateWildcard(argument, b.budget)
}

func standaloneAggregateWildcard(argument IArgumentContext, budget *parseBudget) bool {
	budget.step()
	if argument.STAR() != nil {
		return true
	}
	var tree antlr.Tree = argument.Expression()
	for tree != nil {
		budget.step()
		if primary, ok := tree.(IPrimaryExpressionContext); ok {
			return primary.STAR() != nil
		}
		if tree.GetChildCount() != 1 {
			return false
		}
		tree = tree.GetChild(0)
	}
	return false
}

func (b *kqlDataflowBuilder) emitPriorTombstones(ownerID, before int) {
	pipeline, ok := b.ownerPipeline[ownerID]
	if !ok {
		return
	}
	for _, occurrence := range b.owners.source.Occurrences {
		b.budget.step()
		if occurrence.Kind != "stage" || occurrence.OwnerID != ownerID || !occurrence.Removed || occurrence.Span.Start >= before || b.tombstones[occurrence.ID] {
			continue
		}
		input := b.inputScope(pipeline)
		b.budget.input(b.owners.source.Original[occurrence.Span.Start:occurrence.Span.End])
		id := fmt.Sprintf("t%d", len(b.flow.Stages))
		text := b.owners.source.Original[occurrence.Span.Start:occurrence.Span.End]
		b.budget.reserveMetadataStrings(2, id, occurrence.Command, text, "opaque", input)
		stage := DataflowStage{ID: id, Pipeline: pipeline, PipeStage: b.lastPipeStage[pipeline], Command: occurrence.Command, Source: text, Effect: "opaque", Inputs: []ScopeReference{{ScopeID: input}}}
		output := b.scope(pipeline, "opaque", input, "", nil, nil)
		b.budget.reserveMetadataStrings(0, output)
		stage.OutputScopeID = output
		b.flow.Stages = append(b.flow.Stages, stage)
		b.stageByOwner[occurrence.ID] = len(b.flow.Stages) - 1
		b.current[pipeline] = stage.OutputScopeID
		b.tombstones[occurrence.ID] = true
		b.diagnostic(&stage, "unsupported_stage_dataflow", "removed "+occurrence.Command+" stage has unrepresented output")
	}
}

func isKQLRetainCommand(command string) bool {
	switch strings.ToLower(command) {
	case "sort", "order", "take", "limit", "top":
		return true
	default:
		return false
	}
}

func (b *kqlDataflowBuilder) lookupValue(scopeID, field string) FieldBindingRef {
	ref, _ := b.lookupValueWithDeclaredName(scopeID, field)
	return ref
}

// lookupValueWithDeclaredName keeps binding attribution and known formal names
// separate. A visible active formal can resolve through an open actual as input
// without losing the declaration fact. Removals/closed scopes still stop this
// same walker before any hidden formal declaration is reached.
func (b *kqlDataflowBuilder) lookupValueWithDeclaredName(scopeID, field string) (FieldBindingRef, bool) {
	declared := false
	ref := FieldBindingRef{ScopeID: scopeID, Kind: "unknown"}
	flow := b.flow
	path := ""
	if b.extractor != nil && b.extractor.bindingContext != nil {
		path = b.extractor.bindingContext.path
	}
	originPath := path
	for current := scopeID; current != ""; {
		b.budget.step()
		index, err := strconv.Atoi(strings.TrimPrefix(current, "s"))
		if err != nil || index < 0 || index >= len(flow.Scopes) {
			sourceAbort("dangling scope during lookup")
		}
		scope := flow.Scopes[index]
		for _, id := range scope.BindingIDs {
			b.budget.step()
			index, err := strconv.Atoi(strings.TrimPrefix(id, "b"))
			if err != nil || index < 0 || index >= len(flow.Bindings) {
				sourceAbort("dangling binding during lookup")
			}
			if flow.Bindings[index].Field == field {
				ref.Kind = "binding"
				ref.BindingID = id
				if path != originPath {
					ref.BindingQueryPath = path
				}
				return ref, declared
			}
		}
		for _, removed := range scope.RemovedFields {
			b.budget.step()
			if removed == field {
				ref.Kind = "absent"
				return ref, declared
			}
		}
		if scope.Mode == "parameter" || scope.Mode == "reference" {
			context := b.extractor.bindingContext
			if scope.Mode == "parameter" && context.activeInvocation(scope.InvocationID) {
				visible := false
				for _, column := range scope.ParameterFields {
					b.budget.step()
					if column.Name == field {
						visible = true
						break
					}
				}
				if !visible {
					ref.Kind = "absent"
					return ref, declared
				}
				declared = true
			}
			if scope.Target == nil {
				return ref, declared
			}
			nextPath := scope.Target.QueryPath
			if nextPath == "" {
				nextPath = path
			}
			next := context.session.flows[nextPath]
			if next == nil {
				return ref, declared
			}
			flow = next
			path = nextPath
			current = scope.Target.ScopeID
			continue
		}
		switch scope.Mode {
		case "input":
			ref.Kind = "input"
			return ref, declared
		case "closed":
			ref.Kind = "absent"
			return ref, declared
		case "opaque":
			return ref, declared
		case "inherit":
			current = scope.ParentID
		default:
			sourceAbort("invalid scope mode")
		}
	}
	return ref, declared
}

func (b *kqlDataflowBuilder) lookup(scopeID, field string) *FieldBindingRef {
	ref := b.lookupValue(scopeID, field)
	b.budget.reserveMetadataStrings(1, ref.ScopeID, ref.Kind, ref.BindingID, ref.BindingQueryPath)
	return &ref
}

func (b *kqlDataflowBuilder) lookupBindingInput(binding FieldBinding, owner *QueryDataflow, path string) FieldBindingRef {
	if owner == b.flow {
		return b.lookupValue(binding.InputScopeID, binding.Field)
	}
	proxy := *b
	proxy.flow = owner
	extractor := *b.extractor
	context := *extractor.bindingContext
	context.path = path
	extractor.bindingContext = &context
	proxy.extractor = &extractor
	return proxy.lookupValue(binding.InputScopeID, binding.Field)
}

// These bindings describe derived outputs, not the physical row value named
// by an authored input expression. Annotation and public graph validation use
// the same owner, including bindings reached through invocation query paths.
func bindingHasNoRowValueIdentity(flow *QueryDataflow, binding FieldBinding, budget *parseBudget) bool {
	if binding.Kind == "generated" {
		return true
	}
	for _, stage := range flow.Stages {
		budget.step()
		if stage.ID == binding.StageID {
			return stage.Command == makeSeriesCommand || isMVExpandCommand(stage.Command)
		}
	}
	return false
}

// bindingOwnerAndSources shares the existing local/foreign annotation owner.
func (b *kqlDataflowBuilder) bindingOwnerAndSources(ref FieldBindingRef) (*QueryDataflow, FieldBinding, map[string]string) {
	path := ref.BindingQueryPath
	owner, sources := b.flow, b.bindingSources
	if path != "" {
		owner = b.extractor.bindingContext.session.flows[path]
		if owner != b.flow {
			sources = b.extractor.bindingContext.session.bindingSources[owner]
		}
	}
	index, _ := strconv.Atoi(strings.TrimPrefix(ref.BindingID, "b"))
	return owner, owner.Bindings[index], sources
}

func (b *kqlDataflowBuilder) annotate(conditions []Condition) {
	for i := range conditions {
		b.budget.step()
		condition := &conditions[i]
		stageIndex, ok := b.stageByPosition[dataflowOperatorInfo{PipeStage: condition.PipeStage, Pipeline: condition.Pipeline}]
		if !ok {
			continue
		}
		stage := b.flow.Stages[stageIndex]
		if len(stage.Inputs) == 0 {
			continue
		}
		b.budget.reserveMetadataStrings(0, stage.ID, stage.Inputs[0].ScopeID)
		condition.StageID, condition.InputScopeID = stage.ID, stage.Inputs[0].ScopeID
		condition.FieldBinding = b.lookup(condition.InputScopeID, condition.Field)
		b.annotateOperand(condition.RHS, condition.InputScopeID, &stage)
		if condition.FieldBinding.Kind == "binding" {
			bindingFlow, binding, sources := b.bindingOwnerAndSources(*condition.FieldBinding)
			condition.IsComputed = binding.Kind != "passthrough" || b.lookupBindingInput(binding, bindingFlow, condition.FieldBinding.BindingQueryPath).Kind == "binding"
			if bindingHasNoRowValueIdentity(bindingFlow, binding, b.budget) {
				condition.SourceField = ""
			} else if condition.IsComputed {
				if sourceField, found := sources[binding.ID]; found {
					condition.SourceField = sourceField
				} else {
					condition.SourceField = sourceFieldForBinding(binding.Expression)
				}
			} else {
				condition.SourceField = ""
			}
		} else {
			condition.IsComputed = false
			condition.SourceField = ""
		}
		if condition.FieldBinding.Kind == "unknown" || condition.FieldBinding.Kind == "absent" {
			code := "unresolved_field_binding"
			if condition.FieldBinding.Kind == "absent" {
				code = "field_not_in_scope"
			}
			b.diagnostic(&stage, code, "field "+condition.Field+" cannot be resolved in "+condition.InputScopeID)
		}
	}
}

func sourceFieldForBinding(expression string) string {
	expression = strings.TrimSpace(expression)
	if decoded := decodeKQLIdentifier(expression); decoded != expression {
		return decoded
	}
	if len(expression) > 1 && expression[0] >= '0' && expression[0] <= '9' {
		allName, hasLetter := true, false
		for i := 1; i < len(expression); i++ {
			if !isIdentChar(expression[i]) {
				allName = false
				break
			}
			if isIdentStart(expression[i]) {
				hasLetter = true
			}
		}
		if allName && hasLetter {
			return expression
		}
	}
	return firstFieldInExpressionText(expression)
}

func (b *kqlDataflowBuilder) annotateOperand(operand *Operand, scopeID string, stage *DataflowStage) {
	b.budget.step()
	if operand == nil {
		return
	}
	if operand.Kind == OperandField {
		operand.FieldBinding = b.lookup(scopeID, operand.Value)
		if operand.FieldBinding.Kind == "unknown" || operand.FieldBinding.Kind == "absent" {
			code := "unresolved_field_binding"
			if operand.FieldBinding.Kind == "absent" {
				code = "field_not_in_scope"
			}
			b.diagnostic(stage, code, "field "+operand.Value+" cannot be resolved in "+scopeID)
		}
	}
	for i := range operand.Items {
		b.annotateOperand(&operand.Items[i], scopeID, stage)
	}
}

func (b *kqlDataflowBuilder) annotateLeaves() {
	findStage := func(ctx antlr.ParserRuleContext) (DataflowStage, bool) {
		for parent := ctx.GetParent(); parent != nil; parent = parent.GetParent() {
			b.budget.step()
			operator, ok := parent.(*TabularOperatorContext)
			if !ok {
				continue
			}
			info, ok := b.extractor.dataflowOperators[operator]
			if !ok {
				break
			}
			index, ok := b.stageByPosition[info]
			if !ok {
				break
			}
			return b.flow.Stages[index], true
		}
		return DataflowStage{}, false
	}
	for ctx, leaf := range b.extractor.expressionLeaves {
		b.budget.step()
		if leaf == nil || leaf.Scalar == nil {
			continue
		}
		stage, ok := findStage(ctx)
		if !ok || len(stage.Inputs) == 0 {
			continue
		}
		b.budget.reserveMetadataStrings(0, stage.ID, stage.Inputs[0].ScopeID)
		leaf.Scalar.StageID, leaf.Scalar.InputScopeID = stage.ID, stage.Inputs[0].ScopeID
		if leaf.Scalar.RelativeTime != nil {
			leaf.Scalar.RelativeTime.FieldBinding = b.lookup(stage.Inputs[0].ScopeID, leaf.Scalar.RelativeTime.Field)
		}
	}
	for ctx, leaf := range b.extractor.searchLeaves {
		b.budget.step()
		if leaf == nil || leaf.Search == nil {
			continue
		}
		stage, ok := DataflowStage{}, false
		if index, found := b.stageBySearch[ctx]; found {
			candidate := b.flow.Stages[index]
			if candidate.Pipeline == leaf.Search.Pipeline && candidate.PipeStage == leaf.Search.PipeStage {
				stage, ok = candidate, true
			}
		}
		if !ok {
			if index, found := b.stageByPosition[dataflowOperatorInfo{Pipeline: leaf.Search.Pipeline, PipeStage: leaf.Search.PipeStage}]; found {
				stage = b.flow.Stages[index]
				ok = stage.Pipeline == leaf.Search.Pipeline && stage.PipeStage == leaf.Search.PipeStage
			}
		}
		if !ok || len(stage.Inputs) == 0 {
			continue
		}
		b.budget.reserveMetadataStrings(0, stage.ID, stage.Inputs[0].ScopeID)
		leaf.Search.StageID, leaf.Search.InputScopeID = stage.ID, stage.Inputs[0].ScopeID
	}
}

func fieldBindingIdentity(ref *FieldBindingRef) string {
	if ref == nil {
		return "0"
	}
	field := func(s string) string { return strconv.Itoa(len(s)) + ":" + s }
	identity := "1" + field(ref.ScopeID) + field(ref.Kind) + field(ref.BindingID)
	if ref.BindingQueryPath != "" {
		identity += field(ref.BindingQueryPath)
	}
	return identity
}

func cloneFieldBindingRef(ref *FieldBindingRef, budget *parseBudget) *FieldBindingRef {
	budget.step()
	if ref == nil {
		return nil
	}
	budget.reserveMetadataStrings(1, ref.ScopeID, ref.Kind, ref.BindingID, ref.BindingQueryPath)
	copy := *ref
	return &copy
}

func cloneQueryDataflow(flow *QueryDataflow, budget *parseBudget) *QueryDataflow {
	budget.step()
	if flow == nil {
		return nil
	}
	budget.reserveMetadataStrings(1, flow.OutputScopeID)
	copy := &QueryDataflow{Complete: flow.Complete, OutputScopeID: flow.OutputScopeID}

	if len(flow.Scopes) > 0 {
		budget.reserveMetadata(len(flow.Scopes), 0)
		copy.Scopes = make([]FieldScope, len(flow.Scopes))
		for i, scope := range flow.Scopes {
			budget.step()
			budget.input(scope.Source)
			budget.reserveMetadataStrings(0, scope.ID, scope.ParentID, scope.Mode, scope.Source, scope.SourceKind, scope.InvocationID)
			copy.Scopes[i] = scope
			copy.Scopes[i].Target = cloneScopeReference(scope.Target, budget)
			copy.Scopes[i].FormalOrdinal = cloneFormalOrdinal(scope.FormalOrdinal, budget)
			copy.Scopes[i].ParameterFields = cloneBindingColumns(scope.ParameterFields, budget)
			copy.Scopes[i].BindingIDs = cloneDataflowStrings(scope.BindingIDs, budget)
			copy.Scopes[i].RemovedFields = cloneDataflowStrings(scope.RemovedFields, budget)
		}
	}
	if len(flow.Stages) > 0 {
		budget.reserveMetadata(len(flow.Stages), 0)
		copy.Stages = make([]DataflowStage, len(flow.Stages))
		for i, stage := range flow.Stages {
			budget.step()
			budget.input(stage.Source)
			budget.reserveMetadataStrings(0, stage.ID, stage.Command, stage.Source, stage.RowCountLiteral, stage.Effect, stage.OutputScopeID, stage.InvocationID)
			copy.Stages[i] = stage
			copy.Stages[i].BindingIDs = cloneDataflowStrings(stage.BindingIDs, budget)
			if len(stage.Inputs) > 0 {
				budget.reserveMetadata(len(stage.Inputs), 0)
				for _, input := range stage.Inputs {
					budget.step()
					budget.reserveMetadataStrings(0, input.QueryPath, input.ScopeID)
				}
				copy.Stages[i].Inputs = append([]ScopeReference(nil), stage.Inputs...)
			}
		}
	}
	if len(flow.Bindings) > 0 {
		budget.reserveMetadata(len(flow.Bindings), 0)
		for _, binding := range flow.Bindings {
			budget.step()
			budget.input(binding.Expression)
			budget.reserveMetadataStrings(0, binding.ID, binding.StageID, binding.Field, binding.Kind, binding.Expression, binding.InputScopeID, binding.DeclaredType)
		}
		copy.Bindings = append([]FieldBinding(nil), flow.Bindings...)
	}
	if len(flow.Diagnostics) > 0 {
		budget.reserveMetadata(len(flow.Diagnostics), 0)
		for _, diagnostic := range flow.Diagnostics {
			budget.step()
			budget.reserveMetadataStrings(0, diagnostic.Code, diagnostic.StageID, diagnostic.Message)
		}
		copy.Diagnostics = append([]DataflowDiagnostic(nil), flow.Diagnostics...)
	}
	return copy
}

func cloneDataflowStrings(values []string, budget *parseBudget) []string {
	budget.step()
	if len(values) == 0 {
		return nil
	}
	budget.reserveMetadata(len(values), 0)
	for _, value := range values {
		budget.step()
		budget.reserveMetadataStrings(0, value)
	}
	return append([]string(nil), values...)
}

// finalizeDataflow checks the published graph after recursive child results
// exist. An invalid link is an extraction failure, never an incomplete graph.
func finalizeDataflow(result *ParseResult, budget *parseBudget) {
	if result == nil || result.Dataflow == nil && result.BindingGraph == nil {
		return
	}
	index := validateInvocationDataflow(result, budget)
	seenResults := map[*ParseResult]bool{}
	var check func(*ParseResult)
	check = func(current *ParseResult) {
		budget.step()
		if current == nil {
			return
		}
		if seenResults[current] {
			sourceAbort("invalid or cyclic child dataflow")
		}
		seenResults[current] = true
		if current.Dataflow == nil {
			for _, join := range current.Joins {
				budget.step()
				if join.Subsearch != nil {
					check(join.Subsearch)
				}
			}
			delete(seenResults, current)
			return
		}
		flow := current.Dataflow
		budget.reserveWork(len(flow.Scopes))
		budget.reserveWork(len(flow.Stages))
		budget.reserveWork(len(flow.Stages))
		budget.reserveWork(len(flow.Stages))
		budget.reserveWork(len(flow.Bindings))
		scopes := make(map[string]FieldScope, len(flow.Scopes))
		stages := make(map[string]DataflowStage, len(flow.Stages))
		aggregateStages := make(map[dataflowOperatorInfo]string)
		bindings := make(map[string]FieldBinding, len(flow.Bindings))
		outputOwnerCounts := make(map[string]int, len(flow.Stages))
		ownedBindingCounts := make(map[string]int, len(flow.Stages))
		for _, scope := range flow.Scopes {
			budget.step()
			if scope.ID == "" || scopes[scope.ID].ID != "" || scope.Mode != "input" && scope.Mode != "inherit" && scope.Mode != "closed" && scope.Mode != "opaque" && scope.Mode != "reference" && scope.Mode != "parameter" {
				sourceAbort("invalid or duplicate field scope")
			}
			scopes[scope.ID] = scope
		}
		if _, ok := scopes[flow.OutputScopeID]; !ok {
			sourceAbort("missing selected output scope")
		}
		for _, stage := range flow.Stages {
			budget.step()
			if stage.ID == "" || stages[stage.ID].ID != "" {
				sourceAbort("invalid or duplicate stage")
			}
			if _, ok := scopes[stage.OutputScopeID]; !ok {
				sourceAbort("stage output scope is missing")
			}
			stages[stage.ID] = stage
			outputOwnerCounts[stage.OutputScopeID]++
			if stage.Effect == "aggregate" {
				aggregateStages[dataflowOperatorInfo{PipeStage: stage.PipeStage, Pipeline: stage.Pipeline}] = stage.ID
			}
		}
		for _, binding := range flow.Bindings {
			budget.step()
			if binding.ID == "" || bindings[binding.ID].ID != "" {
				sourceAbort("invalid or duplicate binding")
			}
			stage, ok := stages[binding.StageID]
			if !ok {
				sourceAbort("binding stage is missing")
			}
			if binding.Kind == "generated" {
				if stage.Effect != "generate" || binding.InputScopeID != "" {
					sourceAbort("generated binding has invalid source stage")
				}
				if binding.Ordinal < 0 || binding.Ordinal >= len(stage.BindingIDs) || stage.BindingIDs[binding.Ordinal] != binding.ID {
					sourceAbort("orphan generated binding")
				}
			} else {
				if stage.Effect == "generate" || binding.DeclaredType != "" && !isMVExpandCommand(stage.Command) {
					sourceAbort("ordinary binding has generated metadata")
				}
				if _, ok := scopes[binding.InputScopeID]; !ok {
					sourceAbort("binding input scope is missing")
				}
				if len(stage.Inputs) == 0 || stage.Inputs[0].QueryPath != "" || binding.InputScopeID != stage.Inputs[0].ScopeID || binding.InputScopeID == stage.OutputScopeID {
					sourceAbort("binding read scope is not its stage input")
				}
			}
			bindings[binding.ID] = binding
			ownedBindingCounts[binding.StageID]++
		}
		checkReference := func(ref *FieldBindingRef) {
			budget.step()
			if ref == nil {
				return
			}
			if _, ok := scopes[ref.ScopeID]; !ok {
				sourceAbort("field reference scope is missing")
			}
			switch ref.Kind {
			case "binding":
				_, found := bindings[ref.BindingID]
				if ref.BindingQueryPath != "" {
					target := index.resolve(current, ref.BindingQueryPath)
					if !index.bindingReachable(current, ref) {
						sourceAbort("foreign binding is outside read lineage")
					}
					found = false
					if target.Dataflow != nil {
						for _, binding := range target.Dataflow.Bindings {
							budget.step()
							if binding.ID == ref.BindingID {
								found = true
								break
							}
						}
					}
				}
				if !found || ref.BindingID == "" {
					sourceAbort("field reference binding is missing")
				}
			case "input", "absent", "unknown":
				if ref.BindingID != "" || ref.BindingQueryPath != "" {
					sourceAbort("unbound field reference has binding ID")
				}
			default:
				sourceAbort("invalid field reference kind")
			}
		}
		var checkOperand func(*Operand)
		checkOperand = func(operand *Operand) {
			budget.step()
			if operand == nil {
				return
			}
			checkReference(operand.FieldBinding)
			for i := range operand.Items {
				checkOperand(&operand.Items[i])
			}
		}
		for i := range current.Conditions {
			budget.step()
			condition := &current.Conditions[i]
			if condition.StageID != "" {
				stage, ok := stages[condition.StageID]
				if !ok || len(stage.Inputs) == 0 || stage.Inputs[0].ScopeID != condition.InputScopeID {
					sourceAbort("condition stage or read scope is invalid")
				}
			}
			checkReference(condition.FieldBinding)
			if ref := condition.FieldBinding; ref != nil && ref.Kind == "binding" && condition.SourceField != "" {
				binding := bindings[ref.BindingID]
				if ref.BindingQueryPath != "" {
					target := index.resolve(current, ref.BindingQueryPath)
					if target != nil && target.Dataflow != nil {
						for _, candidate := range target.Dataflow.Bindings {
							budget.step()
							if candidate.ID == ref.BindingID {
								binding = candidate
								break
							}
						}
					}
				}
				ownerFlow := flow
				if ref.BindingQueryPath != "" {
					ownerFlow = index.resolve(current, ref.BindingQueryPath).Dataflow
				}
				if bindingHasNoRowValueIdentity(ownerFlow, binding, budget) {
					sourceAbort("derived field has physical source hint")
				}
			}
			checkOperand(condition.RHS)
		}
		checkPayloadOwner := func(stageID, readScope string) {
			budget.step()
			stage, ok := stages[stageID]
			if !ok || stageID == "" || len(stage.Inputs) == 0 || stage.Inputs[0].ScopeID != readScope || stage.Inputs[0].QueryPath != "" {
				sourceAbort("predicate stage or read scope is invalid")
			}
		}
		var checkExpression func(*ConditionExpression)
		checkExpression = func(expression *ConditionExpression) {
			budget.step()
			if expression == nil {
				return
			}
			if expression.Scalar != nil {
				checkPayloadOwner(expression.Scalar.StageID, expression.Scalar.InputScopeID)
				if expression.Scalar.RelativeTime != nil && expression.Scalar.RelativeTime.FieldBinding != nil {
					ref := expression.Scalar.RelativeTime.FieldBinding
					if ref.ScopeID != expression.Scalar.InputScopeID {
						sourceAbort("relative-time field reference scope is not scalar read scope")
					}
					checkReference(ref)
				}
			}
			if expression.Search != nil {
				checkPayloadOwner(expression.Search.StageID, expression.Search.InputScopeID)
			}
			for _, child := range expression.Children {
				checkExpression(child)
			}
		}
		checkExpression(current.Expression)
		budget.reserveWork(len(flow.Bindings))
		memberOwners := make(map[string]bool, len(flow.Bindings))
		budget.reserveWork(len(current.Aggregations))
		callOrdinals := make(map[dataflowOperatorInfo]int)
		for _, aggregate := range current.Aggregations {
			budget.step()
			coordinate := dataflowOperatorInfo{PipeStage: aggregate.PipeStage, Pipeline: aggregate.Pipeline}
			ordinal := callOrdinals[coordinate]
			callOrdinals[coordinate] = ordinal + 1
			expectedStage := aggregateStages[coordinate]
			if aggregate.Result != nil {
				result := aggregate.Result
				if result.CallOrdinal != ordinal {
					sourceAbort("aggregate result call ordinal is invalid")
				}
				if !result.Complete {
					if len(result.Outputs) != 0 || result.SchemaUnknown || result.WildcardInputScopeID != "" || aggregate.StageID != "" || aggregate.BindingID != "" || expectedStage != "" {
						sourceAbort("incomplete aggregate result leaked owners")
					}
					continue
				}
				if result.SchemaUnknown {
					stage, ok := stages[expectedStage]
					scope, scopeOK := scopes[stage.OutputScopeID]
					if !ok || !scopeOK || aggregate.Function != "arg_max" || stage.Effect != "aggregate" || aggregate.StageID != expectedStage || aggregate.BindingID != "" || len(result.Outputs) != 0 || len(stage.Inputs) != 1 || stage.Inputs[0].QueryPath != "" || result.WildcardInputScopeID != stage.Inputs[0].ScopeID || !scope.SchemaUnknown || scope.Mode != "opaque" || len(scope.BindingIDs) == 0 || len(scope.BindingIDs) != len(stage.BindingIDs) {
						sourceAbort("invalid symbolic aggregate result")
					}
					for ordinal, id := range scope.BindingIDs {
						budget.step()
						if stage.BindingIDs[ordinal] != id {
							sourceAbort("invalid symbolic binding order")
						}
						binding, ok := bindings[id]
						if !ok || binding.Kind != "group" || binding.Ordinal != ordinal || binding.StageID != stage.ID || binding.InputScopeID != result.WildcardInputScopeID {
							sourceAbort("invalid symbolic group owner")
						}
					}
					continue
				}
				if result.WildcardInputScopeID != "" {
					sourceAbort("unexpected wildcard scope")
				}
				if expectedStage == "" || aggregate.StageID != expectedStage || len(result.Outputs) == 0 {
					sourceAbort("complete aggregate result lacks stage")
				}
				if len(result.Outputs) == 1 {
					if aggregate.Column != result.Outputs[0].Column || aggregate.BindingID != result.Outputs[0].BindingID {
						sourceAbort("single result legacy identity mismatch")
					}
				} else if aggregate.Column != "" || aggregate.BindingID != "" {
					sourceAbort("multiple result has scalar legacy identity")
				}
				for i, output := range result.Outputs {
					budget.step()
					binding, ok := bindings[output.BindingID]
					budget.reserveWork(len(output.BindingID))
					if !ok || memberOwners[output.BindingID] || output.Ordinal != i || binding.Kind != "aggregate" || binding.StageID != expectedStage || binding.Field != output.Column || binding.Expression != result.Expression {
						sourceAbort("aggregate member owner is invalid")
					}
					budget.reserveWork(1)
					memberOwners[output.BindingID] = true
				}
				continue
			}
			if aggregate.StageID == "" && aggregate.BindingID == "" {
				if expectedStage != "" {
					sourceAbort("represented aggregate lacks binding owner")
				}
				continue
			}
			binding, ok := bindings[aggregate.BindingID]
			if !ok || memberOwners[aggregate.BindingID] || binding.Kind != "aggregate" || expectedStage != aggregate.StageID || binding.StageID != aggregate.StageID || binding.Field != aggregate.Column {
				sourceAbort("aggregate binding owner is invalid")
			}
			budget.reserveWork(len(aggregate.BindingID) + 1)
			memberOwners[aggregate.BindingID] = true
		}

		for _, binding := range flow.Bindings {
			budget.step()
			if binding.Kind == "aggregate" && !memberOwners[binding.ID] {
				sourceAbort("orphan aggregate result binding")
			}
		}
		for _, scope := range flow.Scopes {
			budget.step()
			if scope.SchemaUnknown {
				found := false
				for _, a := range current.Aggregations {
					budget.step()
					if a.Result != nil && a.Result.SchemaUnknown && a.StageID != "" && stages[a.StageID].OutputScopeID == scope.ID {
						found = true
					}
				}
				if !found {
					sourceAbort("orphan schema unknown scope")
				}
			}
			if scope.Mode == "input" && scope.ParentID != "" || scope.Mode == "inherit" && scope.ParentID == "" {
				sourceAbort("invalid scope parent mode")
			}
			if scope.ParentID != "" {
				if _, ok := scopes[scope.ParentID]; !ok {
					sourceAbort("scope parent is missing")
				}
			}
			for _, id := range scope.BindingIDs {
				budget.step()
				if _, ok := bindings[id]; !ok {
					sourceAbort("scope binding is missing")
				}
			}
		}
		for _, stage := range flow.Stages {
			budget.step()
			if stage.Command == makeSeriesCommand {
				validateMakeSeriesStage(flow, stage, scopes[stage.OutputScopeID], outputOwnerCounts[stage.OutputScopeID], ownedBindingCounts[stage.ID], budget)
			}
			if isMVExpandCommand(stage.Command) {
				validateMVExpandStage(flow, stage, scopes[stage.OutputScopeID], outputOwnerCounts[stage.OutputScopeID], ownedBindingCounts[stage.ID], budget)
			}
			if stage.Effect == "generate" {
				scope := scopes[stage.OutputScopeID]
				if stage.PipeStage != -1 || len(stage.Inputs) != 0 || !hasKQLSourceOperatorPrefix(stage.Source, stage.Command, budget) || !constructorTypedSchema(stage.Command) && stage.Command != "print" && stage.Command != "range" || scope.Mode != "closed" || scope.ParentID != "" || scope.Pipeline != stage.Pipeline || len(scope.BindingIDs) != len(stage.BindingIDs) || len(stage.BindingIDs) == 0 || scope.Target != nil || scope.Source != "" || len(scope.RemovedFields) != 0 {
					sourceAbort("invalid generated source stage")
				}
				seenFields := make(map[string]bool)
				budget.reserveWork(len(stage.BindingIDs))
				for ordinal, id := range stage.BindingIDs {
					budget.step()
					binding, ok := bindings[id]
					if !ok || binding.StageID != stage.ID || binding.Kind != "generated" || binding.Ordinal != ordinal || binding.Field == "" || seenFields[binding.Field] || scope.BindingIDs[ordinal] != id || binding.InputScopeID != "" || constructorTypedSchema(stage.Command) && (!constructorScalarType(binding.DeclaredType) || binding.Expression != "") || !constructorTypedSchema(stage.Command) && binding.DeclaredType != "" || stage.Command == "range" && (len(stage.BindingIDs) != 1 || binding.Expression != "") || stage.Command == "print" && binding.Expression == "" {
						sourceAbort("invalid generated source binding")
					}
					seenFields[binding.Field] = true
				}
				if outputOwnerCounts[stage.OutputScopeID] != 1 {
					sourceAbort("generated source output has foreign owner")
				}
				if ownedBindingCounts[stage.ID] != len(stage.BindingIDs) {
					sourceAbort("orphan generated binding")
				}
			}
			for _, id := range stage.BindingIDs {
				budget.step()
				if binding, ok := bindings[id]; !ok || binding.StageID != stage.ID {
					sourceAbort("stage binding owner is invalid")
				}
			}
			for _, input := range stage.Inputs {
				budget.step()
				if input.QueryPath == "" {
					if _, ok := scopes[input.ScopeID]; !ok || input.ScopeID == stage.OutputScopeID {
						sourceAbort("local stage input is invalid")
					}
					continue
				}
				target := index.resolve(current, input.QueryPath)
				if target.Dataflow == nil || target.Dataflow.OutputScopeID != input.ScopeID {
					sourceAbort("child output scope is missing")
				}
			}
		}
		// Parent links and local stage input edges together must form a DAG.
		edges := make(map[string][]string, len(scopes))
		for _, scope := range flow.Scopes {
			budget.step()
			if scope.ParentID != "" {
				edges[scope.ID] = append(edges[scope.ID], scope.ParentID)
			}
		}
		for _, stage := range flow.Stages {
			budget.step()
			for _, input := range stage.Inputs {
				if input.QueryPath == "" {
					edges[stage.OutputScopeID] = append(edges[stage.OutputScopeID], input.ScopeID)
				}
			}
		}
		for _, binding := range flow.Bindings {
			budget.step()
			stage := stages[binding.StageID]
			if binding.InputScopeID != "" {
				edges[stage.OutputScopeID] = append(edges[stage.OutputScopeID], binding.InputScopeID)
			}
		}
		color := make(map[string]uint8, len(scopes))
		var visit func(string)
		visit = func(id string) {
			budget.step()
			if color[id] == 1 {
				sourceAbort("cyclic local scope lineage")
			}
			if color[id] == 2 {
				return
			}
			color[id] = 1
			for _, parent := range edges[id] {
				visit(parent)
			}
			color[id] = 2
		}
		for id := range scopes {
			visit(id)
		}
		for _, join := range current.Joins {
			if join.Subsearch != nil {
				check(join.Subsearch)
			}
		}
		delete(seenResults, current)
	}
	check(result)
	if result.BindingGraph != nil {
		for _, invocation := range result.BindingGraph.Invocations {
			budget.step()
			if invocation.Body != nil {
				check(invocation.Body)
			}
			for _, argument := range invocation.Arguments {
				budget.step()
				if argument.Query != nil {
					check(argument.Query)
				}
			}
		}
	}
}

// Only the entire authored source occurrence can establish a bare binding.
func (b *kqlDataflowBuilder) bareBindingOperand(table ITableNameContext) bool {
	if table == nil || table.Identifier() == nil && table.QUOTED_IDENTIFIER() == nil || b.extractor.isAuthoredAsSource(table) {
		return false
	}
	source := b.extractor.authoredPipelineSource(table)
	if source == "" {
		return false
	}
	if table.QUOTED_IDENTIFIER() != nil {
		name, ok := decodedColumnName(source, b.budget)
		return ok && name != ""
	}
	for i := 0; i < len(source); i++ {
		b.budget.step()
		if !isKQLIdentifierByte(source[i]) {
			return false
		}
	}
	return true
}
