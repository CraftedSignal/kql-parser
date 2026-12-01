// Run only on repository-owned synthetic fixtures; no query data leaves Node.
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const fixture = JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../testdata/kusto_reference_bindings.json'), 'utf8'));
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
const prefix = 'let T=datatable(X:string)["a"]; let V=datatable(X:string)["b"]; ';
if (!Array.isArray(fixture.cases) || fixture.cases.length === 0) throw new Error('no reference binding cases');
let failures = 0;
for (const test of fixture.cases) {
  const probe = test.query.lastIndexOf(test.probe);
  if (!test.name || !test.symbol || !test.probe || probe < 0 || typeof test.alias !== 'boolean') {
    throw new Error(`invalid binding fixture: ${test.name}`);
  }
  const code = Kusto.Language.KustoCode.ParseAndAnalyze(prefix + test.query);
  const syntax = Bridge.toArray(code.GetSyntaxDiagnostics());
  const diagnostics = Bridge.toArray(code.GetDiagnostics());
  // Cases with an unbound name intentionally produce one unknown-table error.
  const expectedDiagnostics = test.alias ? [] : ['KS204'];
  const diagnosticCodes = diagnostics.map(d => d.Code);
  // symbol is the decoded name; probe can begin with a quoted name spelling.
  const symbol = code.GetSpeculativeReferencedSymbol(prefix.length + probe, test.symbol);
  const alias = symbol != null && symbol.Kind === Kusto.Language.Symbols.SymbolKind.Variable;
  if (syntax.length !== 0 || alias !== test.alias || JSON.stringify(diagnosticCodes) !== JSON.stringify(expectedDiagnostics)) {
    failures++;
    console.error(`${test.name}: syntax diagnostics=${syntax.length}, expected alias=${test.alias}, reference alias=${alias}, diagnostics=${diagnosticCodes}`);
  }
}
if (failures !== 0) process.exitCode = 1;
else console.log(`Reference semantic binder agrees on ${fixture.cases.length} source-binding cases (${metadata.name} ${metadata.version}).`);
