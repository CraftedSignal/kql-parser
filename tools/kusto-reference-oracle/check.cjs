// Run only on repository-owned synthetic fixtures; no query data leaves Node.
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const fixturePath = path.resolve(__dirname, '../../testdata/kusto_reference_syntax.json');
const fixture = JSON.parse(fs.readFileSync(fixturePath, 'utf8'));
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
  const diagnostics = Bridge.toArray(Kusto.Language.KustoCode.Parse(test.query).GetDiagnostics());
  const valid = diagnostics.length === 0;
  if (typeof test.valid !== 'boolean' || valid !== test.valid) {
    failures++;
    console.error(`${test.name}: expected valid=${test.valid}; reference returned valid=${valid}`);
  }
}
if (fixture.cases.length === 0) throw new Error('no reference cases');
if (failures !== 0) process.exitCode = 1;
else console.log(`Reference syntax agrees on ${fixture.cases.length} cases (${metadata.name} ${metadata.version}).`);
