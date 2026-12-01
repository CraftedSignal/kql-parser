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
const cases = [...fixture.cases];
for (const matrix of fixture.matrices || []) {
  if (!matrix.name || !matrix.names.length || !matrix.patterns.length) throw new Error('invalid reference matrix');
  for (const pattern of matrix.patterns) {
    if (!pattern.name || typeof pattern.valid !== 'boolean' || pattern.template.split('{name}').length !== 2) {
      throw new Error('invalid reference pattern');
    }
    for (const name of matrix.names) {
      if (!name) throw new Error('empty reference name');
      cases.push({
        name: `${matrix.name}/${pattern.name}/${name}`,
        query: pattern.template.replace('{name}', name),
        valid: pattern.valid,
      });
    }
  }
}
let failures = 0;
for (const test of cases) {
  const diagnostics = Bridge.toArray(Kusto.Language.KustoCode.Parse(test.query).GetDiagnostics());
  const valid = diagnostics.length === 0;
  if (typeof test.valid !== 'boolean' || valid !== test.valid) {
    failures++;
    console.error(`${test.name}: expected valid=${test.valid}; reference returned valid=${valid}`);
  }
}
if (cases.length === 0) throw new Error('no reference cases');
if (failures !== 0) process.exitCode = 1;
else console.log(`Reference syntax agrees on ${cases.length} cases (${metadata.name} ${metadata.version}).`);
