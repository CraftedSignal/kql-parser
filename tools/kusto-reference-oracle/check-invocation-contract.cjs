// Called after the pinned Microsoft Bridge SDK has been initialized.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

function ancestor(code, offset, type) {
  let node = code.Syntax.GetTokenAt(offset);
  while (node && !Bridge.is(node, type)) node = node.Parent;
  assert.ok(node, `missing reference syntax at ${offset}`);
  return node;
}

function checkInvocationContract(metadata) {
  const fixture = JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../testdata/kusto_invocation_contract.json'), 'utf8'));
  assert.equal(fixture.reference_package, metadata.name);
  assert.equal(fixture.reference_version, metadata.version);
  assert.ok(Array.isArray(fixture.cases) && fixture.cases.length > 0);
  let failures = 0;
  for (const test of fixture.cases) {
    try {
      assert.ok(test.name && test.query && Array.isArray(test.diagnostics));
      assert.ok(!(test.columns && (test.mapping_only || test.diagnostics.length)), 'recovery/mapping-only result cannot establish schema');
      const full = fixture.reference_prefix + test.query;
      const code = Kusto.Language.KustoCode.ParseAndAnalyze(full);
      assert.deepEqual(Bridge.toArray(code.GetSyntaxDiagnostics()).map(d => d.Code), []);
      assert.deepEqual(Bridge.toArray(code.GetDiagnostics()).map(d => d.Code).sort(), [...test.diagnostics].sort());
      if (test.columns) {
        assert.ok(Bridge.is(code.ResultType, Kusto.Language.Symbols.TableSymbol));
        assert.deepEqual(Bridge.toArray(code.ResultType.Columns).map(c => `${c.Name}:${c.Type.Name}`), test.columns);
      }
      if (test.arguments) {
        const call = ancestor(code, full.lastIndexOf('F('), Kusto.Language.Syntax.FunctionCallExpression);
        const signature = call.ReferencedSignature;
        assert.ok(signature);
        const args = new (System.Collections.Generic.List$1(Kusto.Language.Syntax.Expression)).ctor();
        const isInvoke = Kusto.Language.Binding.Binder.IsInvokeOperatorFunctionCall(call);
        if (isInvoke) {
          const input = {};
          assert.ok(Kusto.Language.Binding.Binder.TryGetInvokeOperatorExpression(call, input));
          args.add(input.v);
        }
        for (let i = 0; i < call.ArgumentList.Expressions.Count; i++) args.add(call.ArgumentList.Expressions.getItem$1(i).Element$1);
        const mapping = Bridge.toArray(signature.GetArgumentParameters(args)).map((parameter, i) => ({
          text: full.slice(args.getItem(i).TextStart, args.getItem(i).End),
          parameter: parameter.Name,
          implicit: isInvoke && i === 0
        }));
        assert.deepEqual(mapping, test.arguments);
      }
      if (test.formal_spelling) {
        const declaration = ancestor(code, full.indexOf(test.formal_spelling), Kusto.Language.Syntax.NameDeclaration);
        const reference = ancestor(code, full.lastIndexOf(test.formal_spelling), Kusto.Language.Syntax.NameReference);
        assert.equal(reference.SimpleName, test.formal_name);
        assert.ok(reference.ReferencedSymbol);
        assert.equal(reference.ReferencedSymbol, declaration.ReferencedSymbol);
      }
    } catch (error) {
      failures++;
      console.error(`${test.name}: ${error.message}`);
    }
  }
  if (failures) process.exitCode = 1;
  else console.log(`Microsoft Kusto invocation contract matches all ${fixture.cases.length} static binding/visibility controls (${metadata.name} ${metadata.version}).`);
}

module.exports = { checkInvocationContract };
