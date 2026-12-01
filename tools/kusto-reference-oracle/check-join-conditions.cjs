// Run only on repository-owned synthetic fixtures; no query data leaves Node.
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const fixture = JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../testdata/kusto_reference_join_conditions.json'), 'utf8'));
const metadataPath = require.resolve('@kusto/language-service-next/package.json');
const metadata = JSON.parse(fs.readFileSync(metadataPath, 'utf8'));
if (fixture.reference_package !== metadata.name || fixture.reference_version !== metadata.version) {
  throw new Error('fixture and installed Microsoft reference versions differ');
}
const packageDir = path.dirname(metadataPath);
for (const file of ['bridge.js', 'Kusto.Language.Bridge.js']) {
  const name = path.join(packageDir, file);
  vm.runInThisContext(fs.readFileSync(name, 'utf8'), { filename: name });
}
Bridge.init();
let failures = 0;
for (const test of fixture.cases) {
  const schema = test.schema ? fixture.schemas[test.schema] : fixture.schema;
  if (!schema) throw new Error(`unknown schema: ${test.schema}`);
  const query = schema + 'T | where Before == 1 | join kind=inner (V | where Child == 2) on ' + test.condition + ' | where After == 3';
  const code = Kusto.Language.KustoCode.ParseAndAnalyze(query);
  const syntax = Bridge.toArray(code.GetSyntaxDiagnostics());
  const diagnostics = Bridge.toArray(code.GetDiagnostics()).map(d => d.Code);
  if ((syntax.length === 0) !== test.syntax || test.syntax && JSON.stringify(diagnostics) !== JSON.stringify(test.diagnostics)) {
    failures++;
    console.error(`${test.condition}: syntax=${syntax.length}, diagnostics=${diagnostics}`);
  }
}
// Nested ownership controls use the same schema and native binder.
for (const test of fixture.queries || []) {
  const schema = test.schema ? fixture.schemas[test.schema] : fixture.schema;
  if (!schema) throw new Error(`unknown schema: ${test.schema}`);
  const code = Kusto.Language.KustoCode.ParseAndAnalyze(schema + test.query);
  const syntax = Bridge.toArray(code.GetSyntaxDiagnostics());
  const diagnostics = Bridge.toArray(code.GetDiagnostics()).map(d => d.Code);
  if (syntax.length || JSON.stringify(diagnostics) !== JSON.stringify(test.diagnostics)) {
    failures++;
    console.error(`${test.query}: syntax=${syntax.length}, diagnostics=${diagnostics}`);
  }
}
if (!fixture.cases.length) throw new Error('no join condition cases');
if (failures) process.exitCode = 1;
else console.log(`Reference agrees on ${fixture.cases.length + (fixture.queries || []).length} join condition syntax and semantic controls (${metadata.name} ${metadata.version}).`);
