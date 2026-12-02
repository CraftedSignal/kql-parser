// Run only on repository-owned synthetic fixtures; no query data leaves Node.
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const fixture = JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../testdata/kusto_scalar_subquery_scopes.json'), 'utf8'));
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
const prefix = 'let T=datatable(a:long)[1]; ';
if (!Array.isArray(fixture.cases) || fixture.cases.length === 0) throw new Error('no scalar-subquery scope cases');
let failures = 0;
for (const test of fixture.cases) {
  if (!test.name || !test.query) throw new Error('invalid scalar-subquery scope fixture');
  const code = Kusto.Language.KustoCode.ParseAndAnalyze(prefix + test.query);
  const syntax = Bridge.toArray(code.GetSyntaxDiagnostics());
  const diagnostics = Bridge.toArray(code.GetDiagnostics()).map(d => d.Code);
  if (syntax.length !== 0 || diagnostics.length !== 0) {
    failures++;
    console.error(`${test.name}: syntax diagnostics=${syntax.map(d => d.Code)}, semantic diagnostics=${diagnostics}`);
  }
}
if (failures !== 0) process.exitCode = 1;
else console.log(`Microsoft Kusto binder accepts all ${fixture.cases.length} nested scalar-scope cases (${metadata.name} ${metadata.version}).`);
