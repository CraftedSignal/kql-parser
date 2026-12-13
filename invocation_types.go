package kql

// QueryBindingGraph owns the lexical templates and occurrence-specific evaluations
// reachable from a query. IDs are local to one extraction request.
type QueryBindingGraph struct {
	Complete          bool                 `json:"complete"`
	RootEnvironmentID string               `json:"root_environment_id"`
	Declarations      []BindingDeclaration `json:"declarations,omitempty"`
	Environments      []BindingEnvironment `json:"environments,omitempty"`
	Invocations       []BindingInvocation  `json:"invocations,omitempty"`
	Diagnostics       []DataflowDiagnostic `json:"diagnostics,omitempty"`
}
type BindingDeclaration struct {
	ID             string             `json:"id"`
	Name           string             `json:"name"`
	Kind           string             `json:"kind"`
	Tabular        bool               `json:"tabular"`
	NameSpan       AuthoredSourceSpan `json:"name_span"`
	ExpressionSpan AuthoredSourceSpan `json:"expression_span"`
	BodySpan       AuthoredSourceSpan `json:"body_span"`
	Expression     string             `json:"expression"`
	EnvironmentID  string             `json:"environment_id"`
	Formals        []BindingFormal    `json:"formals,omitempty"`
}
type BindingFormal struct {
	Name      string          `json:"name"`
	Ordinal   int             `json:"ordinal"`
	Kind      string          `json:"kind"`
	Type      string          `json:"type,omitempty"`
	Columns   []BindingColumn `json:"columns,omitempty"`
	AnySchema bool            `json:"any_schema,omitempty"`
	Default   string          `json:"default,omitempty"`
}
type BindingColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}
type BindingEnvironment struct {
	ID            string `json:"id"`
	ParentID      string `json:"parent_id,omitempty"`
	Name          string `json:"name,omitempty"`
	DeclarationID string `json:"declaration_id,omitempty"`
	InvocationID  string `json:"invocation_id,omitempty"`
	FormalOrdinal *int   `json:"formal_ordinal,omitempty"`
}
type BindingInvocation struct {
	PredicateResolution string               `json:"predicate_resolution,omitempty"`
	ID                  string               `json:"id"`
	ParentID            string               `json:"parent_id,omitempty"`
	DeclarationID       string               `json:"declaration_id"`
	EnvironmentID       string               `json:"environment_id"`
	Kind                string               `json:"kind"`
	SourceSpan          AuthoredSourceSpan   `json:"source_span"`
	BodySpan            AuthoredSourceSpan   `json:"body_span"`
	Arguments           []InvocationArgument `json:"arguments,omitempty"`
	Body                *ParseResult         `json:"body,omitempty"`
	Complete            bool                 `json:"complete"`
	Diagnostics         []DataflowDiagnostic `json:"diagnostics,omitempty"`
}
type InvocationArgument struct {
	Ordinal       int                 `json:"ordinal"`
	Name          string              `json:"name"`
	Kind          string              `json:"kind"`
	Origin        string              `json:"origin"`
	SourceSpan    *AuthoredSourceSpan `json:"source_span,omitempty"`
	Expression    string              `json:"expression,omitempty"`
	EnvironmentID string              `json:"environment_id"`
	Value         *Operand            `json:"value,omitempty"`
	Input         *ScopeReference     `json:"input,omitempty"`
	Query         *ParseResult        `json:"query,omitempty"`
}
type SemanticQueryBindingGraph struct {
	Complete          bool                        `json:"complete"`
	RootEnvironmentID string                      `json:"root_environment_id"`
	Declarations      []BindingDeclaration        `json:"declarations,omitempty"`
	Environments      []BindingEnvironment        `json:"environments,omitempty"`
	Invocations       []SemanticBindingInvocation `json:"invocations,omitempty"`
	Diagnostics       []DataflowDiagnostic        `json:"diagnostics,omitempty"`
}
type SemanticBindingInvocation struct {
	PredicateResolution string                       `json:"predicate_resolution,omitempty"`
	ID                  string                       `json:"id"`
	ParentID            string                       `json:"parent_id,omitempty"`
	DeclarationID       string                       `json:"declaration_id"`
	EnvironmentID       string                       `json:"environment_id"`
	Kind                string                       `json:"kind"`
	SourceSpan          AuthoredSourceSpan           `json:"source_span"`
	BodySpan            AuthoredSourceSpan           `json:"body_span"`
	Arguments           []SemanticInvocationArgument `json:"arguments,omitempty"`
	Body                *SemanticQuery               `json:"body,omitempty"`
	Complete            bool                         `json:"complete"`
	Diagnostics         []DataflowDiagnostic         `json:"diagnostics,omitempty"`
}
type SemanticInvocationArgument struct {
	Ordinal       int                 `json:"ordinal"`
	Name          string              `json:"name"`
	Kind          string              `json:"kind"`
	Origin        string              `json:"origin"`
	SourceSpan    *AuthoredSourceSpan `json:"source_span,omitempty"`
	Expression    string              `json:"expression,omitempty"`
	EnvironmentID string              `json:"environment_id"`
	Value         *Operand            `json:"value,omitempty"`
	Input         *ScopeReference     `json:"input,omitempty"`
	Query         *SemanticQuery      `json:"query,omitempty"`
}
