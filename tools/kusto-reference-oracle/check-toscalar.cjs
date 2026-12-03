// Check repository-owned synthetic queries against a catalog-backed Kusto binder.
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const fixture = JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../testdata/kusto_reference_toscalar.json'), 'utf8'));
const metadataPath = require.resolve('@kusto/language-service-next/package.json');
const metadata = JSON.parse(fs.readFileSync(metadataPath, 'utf8'));
if (fixture.reference_package !== metadata.name || fixture.reference_version !== metadata.version) {
  throw new Error('fixture and installed Microsoft reference versions differ');
}
for (const file of ['bridge.js', 'Kusto.Language.Bridge.js']) {
  const name = path.join(path.dirname(metadataPath), file);
  vm.runInThisContext(fs.readFileSync(name, 'utf8'), { filename: name });
}
Bridge.init();
const symbols = Kusto.Language.Symbols;
// T deliberately has a U column: toscalar's input cannot bind the outer row.
const t = new symbols.TableSymbol.$ctor7('T', 'a:long,U:long');
const u = new symbols.TableSymbol.$ctor7('U', 'v:long');
const v = new symbols.TableSymbol.$ctor7('V', 'a:long');
const w = new symbols.TableSymbol.$ctor7('W', 'v:long');
const database = new symbols.DatabaseSymbol.ctor('db', [t, u, v, w]);
const globals = Kusto.Language.GlobalState.Default.WithDatabase(database);
if (!Array.isArray(fixture.cases) || fixture.cases.length === 0) throw new Error('no toscalar cases');
let failures = 0;
for (const test of fixture.cases) {
  const position = test.query.lastIndexOf(test.probe);
  if (!test.name || !test.probe || position < 0 || !Number.isInteger(test.symbol_kind)) {
    throw new Error(`invalid toscalar fixture: ${test.name}`);
  }
  const code = Kusto.Language.KustoCode.ParseAndAnalyze(test.query, globals);
  const diagnostics = Bridge.toArray(code.GetDiagnostics()).map(d => d.Code);
  let reference = code.Syntax.GetTokenAt(position);
  while (reference && !Bridge.is(reference, Kusto.Language.Syntax.NameReference)) reference = reference.Parent;
  const symbol = reference && reference.ReferencedSymbol;
  if (diagnostics.length !== 0 || !reference || reference.SimpleName !== test.probe || !symbol || symbol.Kind !== test.symbol_kind) {
    failures++;
    console.error(`${test.name}: diagnostics=${diagnostics}, name=${reference && reference.SimpleName}, symbol kind=${symbol && symbol.Kind}, expected=${test.symbol_kind}`);
  }
}
if (failures !== 0) process.exitCode = 1;
else console.log(`Reference semantic binder agrees on ${fixture.cases.length} toscalar cases (${metadata.name} ${metadata.version}).`);
