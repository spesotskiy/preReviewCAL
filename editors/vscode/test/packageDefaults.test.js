'use strict';

const { describe, it } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const PACKAGE_JSON_PATH = path.join(__dirname, '..', 'package.json');

function loadPackageJson() {
  return JSON.parse(fs.readFileSync(PACKAGE_JSON_PATH, 'utf8'));
}

describe('package.json configurationDefaults', () => {
  it('enables editor.formatOnType for [cal] by default', () => {
    const pkg = loadPackageJson();
    const defaults = pkg.contributes && pkg.contributes.configurationDefaults;
    assert.ok(defaults, 'missing contributes.configurationDefaults');
    assert.equal(defaults['[cal]'] && defaults['[cal]']['editor.formatOnType'], true);
  });

  it('declares prereviewcal.formatGroupThreshold as an integer grouped at 5', () => {
    const pkg = loadPackageJson();
    const properties = pkg.contributes.configuration.properties;
    const setting = properties['prereviewcal.formatGroupThreshold'];
    assert.ok(setting, 'missing prereviewcal.formatGroupThreshold');
    assert.equal(setting.type, 'integer');
    assert.equal(setting.default, 5);
    assert.equal(setting.minimum, 0);
  });

  it('keeps existing token color customizations in place', () => {
    const pkg = loadPackageJson();
    const defaults = pkg.contributes.configurationDefaults;
    assert.ok(
      defaults['editor.tokenColorCustomizations'],
      'missing editor.tokenColorCustomizations',
    );
    assert.ok(
      defaults['editor.tokenColorCustomizations'].textMateRules,
      'missing editor.tokenColorCustomizations.textMateRules',
    );
    assert.ok(
      defaults['editor.semanticTokenColorCustomizations'],
      'missing editor.semanticTokenColorCustomizations',
    );
  });
});
