// Independently authored expectations; never record SDK output into the fixture.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const projection = process.argv[2] === '--projection-selectors';
assert.ok(process.argv.length === 2 || (process.argv.length === 3 && projection), 'unknown fixture mode');
const fixture = JSON.parse(fs.readFileSync(path.resolve(__dirname, projection ? '../../testdata/kusto_projection_selectors_contract.json' : '../../testdata/kusto_constructor_contract.json'), 'utf8'));
const metadataPath = require.resolve('@kusto/language-service-next/package.json');
const metadata = JSON.parse(fs.readFileSync(metadataPath, 'utf8'));
assert.equal(fixture.reference_package, metadata.name);
assert.equal(fixture.reference_version, metadata.version);
assert.equal(fixture.cases.length, projection ? 17 : 16, 'bounded matrix must not be empty or stale');
for (const file of ['bridge.js', 'Kusto.Language.Bridge.js']) {
  const name = path.join(path.dirname(metadataPath), file);
  vm.runInThisContext(fs.readFileSync(name, 'utf8'), { filename: name });
}
Bridge.init();
const names = new Set();
let failures = 0;
for (const test of fixture.cases) {
  try {
    assert.ok(test.name && test.query && test.intent);
    assert.ok(!names.has(test.name), 'duplicate case name');
    names.add(test.name);
    assert.ok(Array.isArray(test.syntax_diagnostics) && Array.isArray(test.diagnostics));
    const rejected = test.syntax_diagnostics.length + test.diagnostics.length > 0;
    assert.equal(Array.isArray(test.columns), !rejected, 'only diagnostic-free controls establish schema');
    const code = Kusto.Language.KustoCode.ParseAndAnalyze(test.query);
    assert.deepEqual(Bridge.toArray(code.GetSyntaxDiagnostics()).map(d => d.Code).sort(), [...test.syntax_diagnostics].sort(), 'syntax diagnostics');
    assert.deepEqual(Bridge.toArray(code.GetDiagnostics()).map(d => d.Code).sort(), [...test.diagnostics].sort(), 'semantic diagnostics');
    if (test.columns) {
      assert.ok(Bridge.is(code.ResultType, Kusto.Language.Symbols.TableSymbol), 'result must be tabular');
      assert.deepEqual(Bridge.toArray(code.ResultType.Columns).map(c => `${c.Name}:${c.Type.Name}`), test.columns, 'ordered output schema');
    }
    console.log(`PASS ${test.name}${test.evidence_boundary ? ' [evidence boundary]' : ''}`);
  } catch (error) {
    failures++;
    console.error(`FAIL ${test.name}: ${error.message}`);
  }
}
if (failures) process.exitCode = 1;
else console.log(`Microsoft Kusto ${projection ? "projection selectors" : "constructor"} contract matches all ${fixture.cases.length} static diagnostic/schema controls (${metadata.name} ${metadata.version}).`);
