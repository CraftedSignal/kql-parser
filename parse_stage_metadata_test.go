package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestRemovedParseOperatorsRetainAuthoredPipelineStages(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  []string
	}{
		{
			name:  "parse before filter",
			query: `T | parse Text with "id=" Id | where Id == "a"`,
			want:  []string{"parse", "where"},
		},
		{
			name:  "parse between operators",
			query: `T | where A == 1 | parse Text with "id=" Id | extend N = Id | where N == "a"`,
			want:  []string{"where", "parse", "extend", "where"},
		},
		{
			name:  "multiple parse operators",
			query: `T | parse Text with "id=" Id | parse Id with "x=" X | where X == "a"`,
			want:  []string{"parse", "parse", "where"},
		},
		{
			name:  "parse-where before parse",
			query: `T | parse-where Text with "id=" Id | parse Id with "x=" X | where X == "a"`,
			want:  []string{"parse-where", "parse", "where"},
		},
		{
			name:  "parse before parse-where",
			query: `T | parse Text with "id=" Id | parse-where Id with "x=" X | where X == "a"`,
			want:  []string{"parse", "parse-where", "where"},
		},
		{
			name:  "parse-where before filter",
			query: `T | parse-where Text with "id=" Id | where Id == "a"`,
			want:  []string{"parse-where", "where"},
		},
		{
			name:  "authored take remains distinct",
			query: `T | parse Text with "id=" Id | take 5 | where Id == "a"`,
			want:  []string{"parse", "take", "where"},
		},
		{
			name:  "scalar text containing parse operator",
			query: `T | extend Message = "| parse Text with id=" | where X == 1`,
			want:  []string{"extend", "where"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert := func(t *testing.T, pipelines []Pipeline, dataflow *QueryDataflow, conditions []Condition) {
				t.Helper()
				if dataflow == nil {
					t.Fatal("missing dataflow")
				}
				if len(pipelines) != 1 {
					t.Fatalf("pipeline count = %d, want one", len(pipelines))
				}
				if got := pipelines[0].Operators; got != len(test.want) {
					t.Fatalf("pipeline operator count = %d, want authored count %d", got, len(test.want))
				}
				if len(dataflow.Stages) != len(test.want) {
					t.Fatalf("stage count = %d, want %d: %+v", len(dataflow.Stages), len(test.want), dataflow.Stages)
				}
				for i, command := range test.want {
					stage := dataflow.Stages[i]
					if stage.Command != command || stage.Pipeline != 0 || stage.PipeStage != i {
						t.Errorf("stage %d = {command:%q pipeline:%d pipe_stage:%d}, want command=%q pipeline=0 pipe_stage=%d", i, stage.Command, stage.Pipeline, stage.PipeStage, command, i)
					}
					if command == "parse" || command == "parse-where" {
						if !strings.HasPrefix(stage.Source, command+" ") || stage.Effect != "opaque" {
							t.Errorf("authored %s stage lost its source or opaque effect: %+v", command, stage)
						}
					}
				}
				for _, condition := range conditions {
					if condition.PipeStage < 0 || condition.PipeStage >= len(dataflow.Stages) {
						t.Errorf("condition %q has invalid pipe stage %d", condition.Field, condition.PipeStage)
						continue
					}
					stage := dataflow.Stages[condition.PipeStage]
					if condition.StageID != stage.ID || stage.Command != "where" {
						t.Errorf("condition %q stage ownership = stage %q/%q at %d, want authored where stage", condition.Field, condition.StageID, stage.Command, condition.PipeStage)
					}
				}
			}

			for name, parsed := range map[string]*ParseResult{
				"extract": ExtractConditions(test.query),
				"context": ExtractConditionsContext(context.Background(), test.query),
			} {
				if len(parsed.Errors) != 0 {
					t.Fatalf("%s errors: %v", name, parsed.Errors)
				}
				assertNoSyntheticTake(t, parsed.Commands, parsed.Pipelines, parsed.Dataflow)
				assert(t, parsed.Pipelines, parsed.Dataflow, parsed.Conditions)
			}
			for name, analyzed := range map[string]*SemanticQuery{
				"analyze": AnalyzeQuery(test.query),
				"context": AnalyzeQueryContext(context.Background(), test.query),
			} {
				if len(analyzed.Errors) != 0 {
					t.Fatalf("%s errors: %v", name, analyzed.Errors)
				}
				assertNoSyntheticTake(t, analyzed.Commands, analyzed.Pipelines, analyzed.Dataflow)
				assert(t, analyzed.Pipelines, analyzed.Dataflow, analyzed.Conditions)
			}
		})
	}
}

func assertNoSyntheticTake(t *testing.T, commands []string, pipelines []Pipeline, dataflow *QueryDataflow) {
	t.Helper()
	for _, command := range commands {
		if strings.Contains(command, "take 0") {
			t.Errorf("parser-only take leaked into commands: %v", commands)
		}
	}
	for _, pipeline := range pipelines {
		if strings.Contains(pipeline.Source, "take 0") {
			t.Errorf("parser-only take leaked into pipeline source: %+v", pipeline)
		}
	}
	if dataflow == nil {
		return
	}
	for _, stage := range dataflow.Stages {
		if stage.Command == "take" && stage.Source != "take 5" {
			t.Errorf("unexpected synthetic take stage: %+v", stage)
		}
		if strings.Contains(stage.Source, "take 0") {
			t.Errorf("parser-only take leaked into stage source: %+v", stage)
		}
	}
}

func TestParseStageBeforeNestedUnionKeepsParentStageReferences(t *testing.T) {
	query := `T | parse Text with "id=" Id | union (U | where UId == "x"), V | where Id == "a"`
	check := func(t *testing.T, pipelines []Pipeline, dataflow *QueryDataflow, conditions []Condition) {
		t.Helper()
		if dataflow == nil || len(pipelines) != 3 || pipelines[0].Operators != 3 {
			t.Fatalf("parent pipeline counts lost parse stage: %+v / %+v", pipelines, dataflow)
		}
		if pipelines[1].Parent != 0 || pipelines[1].Operator != "union" || pipelines[1].PipeStage != 1 || pipelines[1].Operators != 1 {
			t.Fatalf("union child location = %+v, want parent stage 1", pipelines[1])
		}
		stageByOwner := map[[2]int]DataflowStage{}
		for _, stage := range dataflow.Stages {
			stageByOwner[[2]int{stage.Pipeline, stage.PipeStage}] = stage
		}
		for _, want := range []struct {
			pipeline int
			stage    int
			command  string
		}{{0, 0, "parse"}, {0, 1, "union"}, {0, 3, "where"}, {1, 1, "where"}} {
			if got := stageByOwner[[2]int{want.pipeline, want.stage}]; got.Command != want.command {
				t.Errorf("stage (%d,%d) = %+v, want %s", want.pipeline, want.stage, got, want.command)
			}
		}
		for _, condition := range conditions {
			stage, ok := stageByOwner[[2]int{condition.Pipeline, condition.PipeStage}]
			if !ok || stage.Command != "where" || condition.StageID != stage.ID {
				t.Errorf("condition %q points at missing or wrong authored stage: %+v", condition.Field, condition)
			}
		}
	}
	parsed := ExtractConditions(query)
	check(t, parsed.Pipelines, parsed.Dataflow, parsed.Conditions)
	analyzed := AnalyzeQuery(query)
	check(t, analyzed.Pipelines, analyzed.Dataflow, analyzed.Conditions)
}

func TestParseStagesKeepNestedPipelineOwnership(t *testing.T) {
	query := `union (T | parse Text with "id=" Id | where Id == "a"), U`
	check := func(t *testing.T, pipelines []Pipeline, dataflow *QueryDataflow, conditions []Condition) {
		t.Helper()
		if dataflow == nil || len(pipelines) != 3 || pipelines[0].Operators != 1 || pipelines[1].Operators != 2 || pipelines[2].Operators != 0 {
			t.Fatalf("nested pipeline counts lost authored parse stage: pipelines=%+v dataflow=%+v", pipelines, dataflow)
		}
		var stages []DataflowStage
		for _, stage := range dataflow.Stages {
			if stage.Pipeline == 1 {
				stages = append(stages, stage)
			}
		}
		if len(stages) != 2 || stages[0].Command != "parse" || stages[0].PipeStage != 0 || stages[1].Command != "where" || stages[1].PipeStage != 1 {
			t.Fatalf("nested authored stages = %+v, want parse@0 then where@1", stages)
		}
		if len(conditions) != 1 || conditions[0].Pipeline != 1 || conditions[0].PipeStage != 1 || conditions[0].StageID != stages[1].ID || conditions[0].FieldBinding == nil || conditions[0].FieldBinding.Kind != "unknown" {
			t.Fatalf("nested predicate ownership/binding = %+v, want where stage and unknown post-parse field", conditions)
		}
	}
	parsed := ExtractConditions(query)
	check(t, parsed.Pipelines, parsed.Dataflow, parsed.Conditions)
	encoded, err := json.Marshal(parsed)
	if err != nil {
		t.Fatal(err)
	}
	var restored ParseResult
	if err := json.Unmarshal(encoded, &restored); err != nil {
		t.Fatal(err)
	}
	check(t, restored.Pipelines, restored.Dataflow, restored.Conditions)

	analyzed := AnalyzeQuery(query)
	check(t, analyzed.Pipelines, analyzed.Dataflow, analyzed.Conditions)
	encoded, err = json.Marshal(analyzed)
	if err != nil {
		t.Fatal(err)
	}
	var semantic SemanticQuery
	if err := json.Unmarshal(encoded, &semantic); err != nil {
		t.Fatal(err)
	}
	check(t, semantic.Pipelines, semantic.Dataflow, semantic.Conditions)
}

func TestParseStagesKeepJoinChildStageCountersIndependent(t *testing.T) {
	query := `T | parse Text with "id=" Id | join (U | parse Raw with "u=" UId | where UId == 1) on Key | where Id == "a"`
	check := func(t *testing.T, pipelines []Pipeline, dataflow, childDataflow *QueryDataflow, childConditions, conditions []Condition) {
		t.Helper()
		if dataflow == nil || len(pipelines) != 2 || pipelines[0].Operators != 3 || pipelines[1].Operators != 2 {
			t.Fatalf("parent/child pipeline counts lost authored parse stages: %+v / %+v", pipelines, dataflow)
		}
		var parentStages []DataflowStage
		for _, stage := range dataflow.Stages {
			if stage.Pipeline == 0 {
				parentStages = append(parentStages, stage)
			}
		}
		if len(parentStages) != 3 || parentStages[0].Command != "parse" || parentStages[0].PipeStage != 0 || parentStages[1].Command != "join" || parentStages[1].PipeStage != 1 || parentStages[2].Command != "where" || parentStages[2].PipeStage != 4 {
			t.Fatalf("parent stage ownership/counters = %+v", parentStages)
		}
		if len(conditions) != 1 || conditions[0].StageID != parentStages[2].ID || conditions[0].PipeStage != 4 || conditions[0].Pipeline != 0 {
			t.Fatalf("parent condition did not retain the post-child stage ordinal: %+v", conditions)
		}
		if childDataflow == nil {
			t.Fatal("missing join child dataflow")
		}
		if len(childDataflow.Stages) != 2 || childDataflow.Stages[0].Command != "parse" || childDataflow.Stages[0].PipeStage != 0 || childDataflow.Stages[1].Command != "where" || childDataflow.Stages[1].PipeStage != 1 {
			t.Fatalf("join child stage counter was not local: %+v", childDataflow.Stages)
		}
		if len(childConditions) != 1 || childConditions[0].StageID != childDataflow.Stages[1].ID || childConditions[0].Pipeline != 0 || childConditions[0].PipeStage != 1 {
			t.Fatalf("join child predicate lost its local stage owner: %+v", childConditions)
		}
	}
	parsed := ExtractConditions(query)
	if len(parsed.Joins) != 1 || parsed.Joins[0].Subsearch == nil {
		t.Fatalf("missing extracted join subsearch: %+v", parsed.Joins)
	}
	check(t, parsed.Pipelines, parsed.Dataflow, parsed.Joins[0].Subsearch.Dataflow, parsed.Joins[0].Subsearch.Conditions, parsed.Conditions)
	analyzed := AnalyzeQuery(query)
	if len(analyzed.Joins) != 1 || analyzed.Joins[0].Subquery == nil {
		t.Fatalf("missing semantic join subquery: %+v", analyzed.Joins)
	}
	check(t, analyzed.Pipelines, analyzed.Dataflow, analyzed.Joins[0].Subquery.Dataflow, analyzed.Joins[0].Subquery.Conditions, analyzed.Conditions)
}

func TestParseStagesInLetBodiesDoNotBecomeRootStages(t *testing.T) {
	for _, query := range []string{
		`let A = T | parse Text with "id=" Id; B | where X == 1`,
		`let A = T | parse Text with "id=" Id; A | where Id == "a"`,
	} {
		for name, result := range map[string]*ParseResult{"extract": ExtractConditions(query), "context": ExtractConditionsContext(context.Background(), query)} {
			if len(result.Errors) != 0 || len(result.Pipelines) != 1 || result.Pipelines[0].Operators != 1 || result.Dataflow == nil || len(result.Dataflow.Stages) != 1 || result.Dataflow.Stages[0].Command != "where" {
				t.Errorf("%s promoted a let-local parse into the selected pipeline for %q: %+v", name, query, result)
			}
			assertNoSyntheticTake(t, result.Commands, result.Pipelines, result.Dataflow)
		}
		for name, result := range map[string]*SemanticQuery{"analyze": AnalyzeQuery(query), "context": AnalyzeQueryContext(context.Background(), query)} {
			if len(result.Errors) != 0 || len(result.Pipelines) != 1 || result.Pipelines[0].Operators != 1 || result.Dataflow == nil || len(result.Dataflow.Stages) != 1 || result.Dataflow.Stages[0].Command != "where" {
				t.Errorf("%s promoted a let-local parse into the selected pipeline for %q: %+v", name, query, result)
			}
			assertNoSyntheticTake(t, result.Commands, result.Pipelines, result.Dataflow)
		}
	}
}

func TestParseStageNormalizationHonorsCancellationAndWorkBudget(t *testing.T) {
	query := `T | parse Text with "id=" Id | where Id == "a"`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result := ExtractConditionsContext(ctx, query); len(result.Errors) == 0 || len(result.Conditions) != 0 {
		t.Fatalf("canceled extraction returned partial parse-stage output: %+v", result)
	}
	if result := AnalyzeQueryContext(ctx, query); len(result.Errors) == 0 || len(result.Conditions) != 0 {
		t.Fatalf("canceled analysis returned partial parse-stage output: %+v", result)
	}
	limits := defaultParseLimits()
	limits.maxWork = 200
	if result := extractConditionsContext(context.Background(), query, limits); !containsString(result.Errors, "parser limit exceeded: work budget") || len(result.Conditions) != 0 {
		t.Fatalf("work-limited extraction returned partial parse-stage output: %+v", result)
	}
	if result := analyzeQueryContext(context.Background(), query, limits); !containsString(result.Errors, "parser limit exceeded: work budget") || len(result.Conditions) != 0 {
		t.Fatalf("work-limited analysis returned partial parse-stage output: %+v", result)
	}
}
