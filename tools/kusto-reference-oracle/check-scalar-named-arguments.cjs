// Check named tabular actuals against a pinned, catalog-backed Kusto binder.
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const fixture = JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../testdata/kusto_scalar_named_arguments.json'), 'utf8'));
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
// T has no U column, so the oracle distinguishes the physical table actual.
const database = new symbols.DatabaseSymbol.ctor('db', [
  new symbols.TableSymbol.$ctor7('T', 'a:long'),
  new symbols.TableSymbol.$ctor7('U', 'x:long'),
]);
const globals = Kusto.Language.GlobalState.Default.WithDatabase(database);
let failures = 0;
for (const test of fixture.cases) {
  const position = test.query.lastIndexOf(test.probe);
  const code = Kusto.Language.KustoCode.ParseAndAnalyze(test.query, globals);
  const diagnostics = Bridge.toArray(code.GetDiagnostics()).map(d => d.Code);
  let reference = code.Syntax.GetTokenAt(position);
  while (reference && !Bridge.is(reference, Kusto.Language.Syntax.NameReference)) reference = reference.Parent;
  const symbol = reference && reference.ReferencedSymbol;
  if (!test.name || position < 0 || diagnostics.length !== 0 || !reference || reference.SimpleName !== test.probe || !symbol || symbol.Kind !== test.symbol_kind) {
    failures++;
    console.error(`${test.name}: diagnostics=${diagnostics}, name=${reference && reference.SimpleName}, symbol kind=${symbol && symbol.Kind}, expected=${test.symbol_kind}`);
  }
}
if (failures !== 0) process.exitCode = 1;
else console.log(`Reference semantic binder agrees on ${fixture.cases.length} named-argument cases (${metadata.name} ${metadata.version}).`);
