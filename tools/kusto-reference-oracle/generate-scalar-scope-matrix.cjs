// Test-only, finite grammar. Expectations below are authored from lexical scope
// and the documented authored-source inventory, never captured from Go output.
const fs = require('fs');
const path = require('path');
const output = path.resolve(__dirname, '../../testdata/kusto_scalar_scope_matrix.json');
const families = [
  { id: 'global-capture', hidden: true, sources: ['U', 'T'],
    reason: 'Nested functions read the global scalar subquery; its ordinary let RHS inventories U.',
    build: nest => `let Q=toscalar(U|count); let Outer=(){${nest('Q')}};` },
  { id: 'formal-shadow', hidden: false, sources: ['U', 'T'],
    reason: 'The Outer scalar formal hides global Q; the authored global RHS still inventories U.',
    build: nest => `let Q=toscalar(U|count); let Outer=(Q:long){${nest('toscalar(Q)')}};`, actual: '1' },
  { id: 'local-shadow', hidden: false, sources: ['U', 'T'],
    reason: 'The innermost scalar local hides global Q; the authored global RHS still inventories U.',
    build: nest => `let Q=toscalar(U|count); let Outer=(){${nest('let Q=1; Q')}};` },
  { id: 'captured-scalar-alias', hidden: true, sources: ['U', 'T'],
    reason: 'Alias captures global Q before a nested Q shadows it.',
    build: nest => `let Q=toscalar(U|count); let Outer=(){let Alias=Q; ${nest('let Q=1; Alias')}};` },
  { id: 'unused-function', hidden: false, sources: ['T'],
    reason: 'The uncalled function does not contribute W or a hidden dependency.',
    build: nest => `let Unused=(){toscalar(W|count)}; let Outer=(){${nest('1')}};` },
  { id: 'forwarded-table-alias', hidden: true, sources: ['T', 'U'],
    reason: 'Formal A and Alias forward actual U into a reachable tabular toscalar.',
    build: nest => `let Consume=(Tab:(v:long)){toscalar(Tab|count)}; let Outer=(A:(v:long)){let Alias=A; ${nest('Consume(Alias)')}};`, actual: 'U' },
  { id: 'unused-table-formal', hidden: false, sources: ['T', 'U'],
    reason: 'A reachable tabular actual inventories U even when Consume returns only a scalar.',
    build: nest => `let Consume=(Tab:(v:long)){1}; let Outer=(A:(v:long)){let Alias=A; ${nest('Consume(Alias)')}};`, actual: 'U' },
  { id: 'captured-table-alias', hidden: true, sources: ['T', 'U'],
    reason: 'Alias captures A=U in declaration scope; the later A=W is not the actual.',
    build: nest => `let Consume=(Tab:(v:long)){toscalar(Tab|count)}; let Outer=(){let A=U; let Alias=A; ${nest('let A=W; Consume(Alias)')}};` },
];
const styles = [
  { id: 'compact', source: "'café🧁scope'", value: 'café🧁scope', format: q => q },
  { id: 'comments', source: '"café\\n🧁scope"', value: 'café\n🧁scope',
    format: q => q.replaceAll('|', ' |\n ').replaceAll(';', "; // café toscalar(W|count) { } fake == 'x'\n") },
  { id: 'quoted', source: '@"café""scope"', value: 'café"scope',
    format: q => q.replace(/\bQ\b/g, "['Qé']").replace(/\bAlias\b/g, "['Aliasé']").replaceAll(';', ';\n ') },
];
const bareReturns = [
  ['captured-scalar-compact', 'let Q=toscalar(U|count); let Outer=(){Q};', ['U', 'T'], true],
  ['captured-scalar-spaced', 'let Q=toscalar(U|count); let Outer=(){ Q };', ['U', 'T'], true],
  ['nested-scalar-compact', 'let Q=toscalar(U|count); let Outer=(){let G=(){Q}; G()};', ['U', 'T'], true],
  ['nested-scalar-spaced', 'let Q=toscalar(U|count); let Outer=(){let G=(){ Q }; G()};', ['U', 'T'], true],
  ['scalar-capture-before-shadow', 'let Q=toscalar(U|count); let Outer=(){let G=(){Q}; let Q=1; G()};', ['U', 'T'], true],
  ['local-scalar-shadow', 'let Q=toscalar(U|count); let Outer=(){let Q=1; let G=(){Q}; G()};', ['U', 'T'], false],
  ['unknown-physical-compact', 'let F=(){U}; let Outer=(){toscalar(F()|count)};', ['U', 'T'], true],
  ['unknown-physical-spaced', 'let F=(){ U }; let Outer=(){toscalar(F()|count)};', ['U', 'T'], true],
  ['global-tabular-alias', 'let Q=U; let F=(){Q}; let Outer=(){toscalar(F()|count)};', ['U', 'T'], true],
  ['local-tabular-alias', 'let F=(){let Q=U; let G=(){Q}; G()}; let Outer=(){toscalar(F()|count)};', ['T', 'U'], true],
  ['own-tabular-formal', 'let F=(Tab:(v:long)){Tab}; let Outer=(){toscalar(F(U)|count)};', ['T', 'U'], true],
  ['captured-tabular-formal', 'let F=(Tab:(v:long)){let G=(){Tab}; G()}; let Outer=(){toscalar(F(U)|count)};', ['T', 'U'], true],
  ['tabular-capture-under-shadow', 'let F=(){let Q=U; let G=(){Q}; let H=(){let Q=W; G()}; H()}; let Outer=(){toscalar(F()|count)};', ['T', 'U'], true],
  ['repeated-distinct-actuals', 'let F=(Tab:(v:long)){let G=(){Tab}; G()}; let Outer=(){toscalar(F(U)|count)+toscalar(F(W)|count)};', ['T', 'U', 'W'], true],
  ['neutral-global-tabular-alias', 'let Q=U; let Consume=(Tab:(v:long)){1}; let Outer=(){Consume(Q)};', ['U', 'T'], false],
  ['neutral-local-tabular-alias', 'let Consume=(Tab:(v:long)){1}; let Outer=(){let Q=U; Consume(Q)};', ['T', 'U'], false],
];
function generateFixture() {
  const cases = [];
  for (const family of families) for (const depth of [1, 2, 3]) for (const style of styles) {
    const nest = leaf => {
      let body = leaf;
      for (let n = depth; n > 0; n--) body = `let Inner${n}=(){${body}}; Inner${n}()`;
      return body;
    };
    const query = style.format(`${family.build(nest)} T|where a==Outer(${family.actual || ''})`)
      + ` | where ['méssage'] == ${style.source}`;
    cases.push({ name: `${family.id}/depth-${depth}/${style.id}`, family: family.id, depth, lexical: style.id,
      query, want_hidden_dependency: family.hidden, expected_sources: family.sources,
      expected_scalar_text: `a==Outer(${family.actual || ''})`,
      expected_field: 'méssage', expected_literal_source: style.source, expected_literal_value: style.value });
  }
  return { reference_package: '@kusto/language-service-next', reference_version: '12.4.1',
    reference_prefix: "let T=datatable(a:long,['méssage']:string)[1,'']; let U=datatable(v:long)[1]; let W=datatable(v:long)[2]; ",
    matrix: { depths: [1, 2, 3], lexical_styles: styles.map(s => s.id), max_query_bytes: 4096,
      families: families.map(f => ({ name: f.id, reason: f.reason })) }, cases,
    regressions: bareReturns.map(([name, prefix, sources, hidden]) => ({ name,
      query: prefix + " T|where a==Outer() | where ['méssage'] == 'café🧁scope'",
      want_hidden_dependency: hidden, expected_sources: sources, expected_scalar_text: 'a==Outer()',
      expected_field: 'méssage', expected_literal_source: "'café🧁scope'", expected_literal_value: 'café🧁scope' })) };
}
function checkFixture() {
  const expected = JSON.stringify(generateFixture(), null, 2) + '\n';
  if (fs.readFileSync(output, 'utf8') !== expected) throw new Error('scalar scope matrix is stale; run npm run generate:scalar-scopes');
}
if (require.main === module) {
  if (process.argv.includes('--check')) checkFixture();
  else fs.writeFileSync(output, JSON.stringify(generateFixture(), null, 2) + '\n');
}
module.exports = { generateFixture, checkFixture };
