// Run only on repository-owned synthetic fixtures; no query data leaves Node.
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const fixture = JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../testdata/kusto_reference_partition_lets.json'), 'utf8'));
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
  const query = fixture.schema + test.query;
  const code = Kusto.Language.KustoCode.ParseAndAnalyze(query);
  const syntax = Bridge.toArray(code.GetSyntaxDiagnostics()).map(d => d.Code);
  const diagnostics = Bridge.toArray(code.GetDiagnostics()).map(d => d.Code);
  if (test.probe) {
    const position = fixture.schema.length + test.query.lastIndexOf(test.probe);
    let reference = code.Syntax.GetTokenAt(position);
    while (reference && !Bridge.is(reference, Kusto.Language.Syntax.NameReference)) reference = reference.Parent;
    if (!reference || reference.TextStart !== position || reference.SimpleName !== test.symbol || !reference.ReferencedSymbol || reference.ReferencedSymbol.Kind !== Kusto.Language.Symbols.SymbolKind[test.symbol_kind]) {
      failures++;
      console.error(`${test.name}: exact reference symbol does not match ${test.symbol_kind}`);
    }
  }
  if (JSON.stringify(syntax) !== JSON.stringify(test.syntax_diagnostics || []) || JSON.stringify(diagnostics) !== JSON.stringify(test.diagnostics)) {
    failures++;
    console.error(`${test.name}: syntax=${syntax.length}, diagnostics=${diagnostics}`);
  }
}
if (!fixture.cases.length) throw new Error('no partition lexical-context cases');
if (failures) process.exitCode = 1;
else console.log(`Reference agrees on ${fixture.cases.length} partition lexical-context syntax and semantic controls (${metadata.name} ${metadata.version}).`);
