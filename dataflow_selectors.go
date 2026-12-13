package kql

import (
	"strconv"
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

type projectionSelector struct {
	exact, prefix, suffix string
	wildcard              bool
}

// projectionNames follows only proven scope edges. visible applies active formal
// column restrictions, while the carried view follows the complete actual.
func (b *kqlDataflowBuilder) projectionNames(scopeID string, visible bool) ([]string, bool) {
	flow := b.flow
	path := ""
	context := b.extractor.bindingContext
	if context != nil {
		path = context.path
	}
	b.budget.reserveWork(2)
	seen := map[string]bool{}
	masked := map[string]bool{}
	var restrictions []map[string]bool
	var names []string
	for scopeID != "" {
		b.budget.step()
		b.budget.reserveWork(len(path) + len(scopeID) + 1)
		key := path + "\x00" + scopeID
		if seen[key] {
			return nil, false
		}
		b.budget.reserveWork(1)
		seen[key] = true
		index, err := strconv.Atoi(strings.TrimPrefix(scopeID, "s"))
		if err != nil || index < 0 || index >= len(flow.Scopes) || flow.Scopes[index].ID != scopeID {
			return nil, false
		}
		scope := flow.Scopes[index]
		for _, id := range scope.BindingIDs {
			b.budget.step()
			i, err := strconv.Atoi(strings.TrimPrefix(id, "b"))
			if err != nil || i < 0 || i >= len(flow.Bindings) || flow.Bindings[i].ID != id {
				return nil, false
			}
			name := flow.Bindings[i].Field
			allowed := true
			for _, restrict := range restrictions {
				b.budget.step()
				if !restrict[name] {
					allowed = false
					break
				}
			}
			if allowed && !masked[name] {
				b.budget.reserveWork(1)
				masked[name] = true
				names = appendTemporary(names, b.budget, name)
			}
		}
		for _, name := range scope.RemovedFields {
			b.budget.step()
			if !masked[name] {
				b.budget.reserveWork(1)
				masked[name] = true
			}
		}
		switch scope.Mode {
		case "closed":
			return names, true
		case "inherit":
			scopeID = scope.ParentID
		case "reference", "parameter":
			if context == nil || scope.Target == nil {
				return nil, false
			}
			if visible && scope.Mode == "parameter" && context.activeInvocation(scope.InvocationID) {
				b.budget.reserveWork(1)
				allowed := map[string]bool{}
				for _, column := range scope.ParameterFields {
					b.budget.step()
					b.budget.reserveWork(1)
					allowed[column.Name] = true
				}
				restrictions = appendTemporary(restrictions, b.budget, allowed)
			}
			next := scope.Target.QueryPath
			if next == "" {
				next = path
			}
			flow = context.session.flows[next]
			if flow == nil {
				return nil, false
			}
			path, scopeID = next, scope.Target.ScopeID
		default:
			return nil, false
		}
	}
	return nil, false
}

func (b *kqlDataflowBuilder) projectionSelectors(list IIdentifierOrWildcardListContext) ([]projectionSelector, bool, bool) {
	if list == nil {
		return nil, false, false
	}
	var result []projectionSelector
	wild := false
	for _, child := range list.GetChildren() {
		b.budget.step()
		if item, ok := child.(IIdentifierOrWildcardContext); ok {
			text := item.GetText()
			b.budget.reserveWork(len(text))
			if strings.Contains(text, "?") || strings.Count(text, "*") > 1 {
				return nil, false, false
			}
			selector := projectionSelector{exact: b.authoredIdentifier(item)}
			if i := strings.IndexByte(text, '*'); i >= 0 {
				selector = projectionSelector{prefix: text[:i], suffix: text[i+1:], wildcard: true}
				wild = true
			}
			result = appendTemporary(result, b.budget, selector)
		} else if token, ok := child.(antlr.TerminalNode); ok && token.GetSymbol().GetTokenType() == KQLParserQUOTED_IDENTIFIER {
			source, found := b.owners.authoredToken(token.GetSymbol(), b.budget)
			if !found {
				sourceAbort("quoted removal lacks authored source")
			}
			name, valid := decodedColumnName(source, b.budget)
			if !valid || name == "" {
				return nil, false, false
			}
			result = appendTemporary(result, b.budget, projectionSelector{exact: name})
		}
	}
	return result, wild, len(result) > 0
}

func (b *kqlDataflowBuilder) selectorMatches(s projectionSelector, name string) bool {
	b.budget.reserveWork(len(name) + len(s.exact) + len(s.prefix) + len(s.suffix) + 1)
	if !s.wildcard {
		return name == s.exact
	}
	return len(name) >= len(s.prefix)+len(s.suffix) && strings.HasPrefix(name, s.prefix) && strings.HasSuffix(name, s.suffix)
}

func (b *kqlDataflowBuilder) planProjectionSelectors(input string, list IIdentifierOrWildcardListContext, keep bool) ([]string, bool) {
	selectors, wild, ok := b.projectionSelectors(list)
	if !ok {
		return nil, false
	}
	if !keep && !wild {
		var removed []string
		for _, s := range selectors {
			removed = appendTemporary(removed, b.budget, s.exact)
		}
		return removed, true
	}
	visible, ok := b.projectionNames(input, true)
	if !ok {
		return nil, false
	}
	carried, ok := b.projectionNames(input, false)
	if !ok {
		return nil, false
	}
	for _, s := range selectors {
		matched := false
		for _, name := range visible {
			if b.selectorMatches(s, name) {
				matched = true
				break
			}
		}
		if !matched {
			return nil, false
		}
	}
	var removed []string
	for _, name := range carried {
		matched := false
		for _, s := range selectors {
			if b.selectorMatches(s, name) {
				matched = true
				break
			}
		}
		if matched != keep {
			removed = appendTemporary(removed, b.budget, name)
		}
	}
	return removed, true
}
