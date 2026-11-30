package kql

// Caller-created graphs need not obey parser limits. Bound both structural
// work and metadata hashed while attributing predicates; opaque text is not read.
const whereHelperMaxWork = 65536
const whereHelperMaxMetadataBytes = 128 << 10

type whereHelperBudget struct{ work, bytes int }

func (b *whereHelperBudget) take(text ...string) bool {
	b.work--
	if b.work < 0 {
		return false
	}
	for _, value := range text {
		if len(value) > b.bytes {
			return false
		}
		b.bytes -= len(value)
	}
	return true
}

// Microsoft documents filter as equivalent to where. Dataflow retains the
// authored command spelling even when the parser uses the WHERE grammar.
func isKQLWhereCommand(command string) bool {
	return command == "where" || command == "filter"
}

func classifyComplexWhere(result *ParseResult) bool {
	if result == nil {
		return false
	}
	budget := whereHelperBudget{work: whereHelperMaxWork, bytes: whereHelperMaxMetadataBytes}
	hasWhere := false
	for _, command := range result.Commands {
		if !budget.take(command) {
			return true
		}
		hasWhere = hasWhere || isKQLWhereCommand(command)
	}
	// Native WHERE is represented in Dataflow, not necessarily in Commands.
	// Keep IDs local to this result; distinct nested pipelines retain their IDs.
	stages := map[string]DataflowStage{}
	if result.Dataflow != nil {
		for _, stage := range result.Dataflow.Stages {
			if !budget.take(stage.ID, stage.Command) {
				return true
			}
			hasWhere = hasWhere || isKQLWhereCommand(stage.Command)
			if stage.ID == "" {
				continue
			}
			if _, exists := stages[stage.ID]; exists {
				stages[stage.ID] = DataflowStage{}
			} else {
				stages[stage.ID] = stage
			}
		}
	}
	whereOrUnknown := func(id string, pipe, pipeline int) bool {
		if !budget.take(id) {
			return true
		}
		stage, ok := stages[id]
		return !ok || stage.Command == "" || isKQLWhereCommand(stage.Command) || stage.PipeStage != pipe || stage.Pipeline != pipeline
	}
	if hasWhere && len(result.Errors) > 0 {
		return true
	}
	for _, condition := range result.Conditions {
		if !budget.take() {
			return true
		}
		complex := condition.Negated
		switch condition.Operator {
		case "matches", "matches_regex", "matches regex", "ipv4_is_in_range", "ipv6_is_in_range", "has_any", "has_all":
			complex = true
		}
		if hasWhere && complex && whereOrUnknown(condition.StageID, condition.PipeStage, condition.Pipeline) {
			return true
		}
	}
	expressions := []*ConditionExpression{result.Expression}
	if result.ExpressionIncomplete {
		expressions = append(expressions, result.ExpressionFragments...)
	}
	for _, expression := range expressions {
		if expression == nil {
			continue
		}
		type frame struct {
			node *ConditionExpression
			exit bool
		}
		stack := []frame{{node: expression}}
		state := map[*ConditionExpression]uint8{}
		for len(stack) > 0 {
			if !budget.take() {
				return true
			}
			next := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			node := next.node
			if node == nil {
				if hasWhere {
					return true
				}
				continue
			}
			if next.exit {
				state[node] = 2
				continue
			}
			if state[node] == 1 {
				if hasWhere {
					return true
				}
				continue
			}
			if state[node] == 2 {
				continue
			}
			state[node] = 1
			switch node.Operator {
			case BooleanScalar:
				// ScalarPredicate is specifically a row filter. Unlike SearchPredicate,
				// a metadata-poor scalar is evidence of a potentially complex WHERE.
				if node.Scalar != nil && whereOrUnknown(node.Scalar.StageID, node.Scalar.PipeStage, node.Scalar.Pipeline) {
					return true
				}
				if hasWhere && (node.Scalar == nil || node.Search != nil || len(node.Children) > 0) {
					return true
				}
			case BooleanSearch:
				if hasWhere && (node.Search == nil || node.Scalar != nil || len(node.Children) > 0 || whereOrUnknown(node.Search.StageID, node.Search.PipeStage, node.Search.Pipeline)) {
					return true
				}
			case BooleanCondition:
				if hasWhere && (node.Scalar != nil || node.Search != nil || len(node.Children) > 0 || node.ConditionIndex < 0 || node.ConditionIndex >= len(result.Conditions)) {
					return true
				}
			case BooleanAnd, BooleanOr:
				if hasWhere && (node.Scalar != nil || node.Search != nil || len(node.Children) == 0) {
					return true
				}
			default:
				if hasWhere {
					return true
				}
			}
			stack = append(stack, frame{node: node, exit: true})
			for _, child := range node.Children {
				if !budget.take() {
					return true
				}
				stack = append(stack, frame{node: child})
			}
		}
	}
	return false
}
