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

  it('declares ripside.formatGroupThreshold as an integer grouped at 5', () => {
    const pkg = loadPackageJson();
    const properties = pkg.contributes.configuration.properties;
    const setting = properties['ripside.formatGroupThreshold'];
    assert.ok(setting, 'missing ripside.formatGroupThreshold');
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

describe('package.json ripSide identity and activation', () => {
  it('is published as ripside with the ripSide display name and unchanged repository URL', () => {
    const pkg = loadPackageJson();
    assert.equal(pkg.name, 'ripside');
    assert.equal(pkg.displayName, 'ripSide (C/AL for NAV 2017)');
    assert.equal(pkg.repository.url, 'https://github.com/spesotskiy/preReviewCAL');
    assert.equal(pkg.contributes.configuration.title, 'ripSide');
  });

  it('activates on both the new and the legacy project config names', () => {
    const pkg = loadPackageJson();
    assert.ok(pkg.activationEvents.includes('workspaceContains:.ripside.json'));
    assert.ok(pkg.activationEvents.includes('workspaceContains:.prereviewcal.json'));
    assert.ok(pkg.activationEvents.includes('onView:ripside.navSync'));
  });

  it('declares every user setting under the ripside namespace', () => {
    const pkg = loadPackageJson();
    const keys = Object.keys(pkg.contributes.configuration.properties).sort();
    assert.deepEqual(keys, [
      'ripside.formatGroupThreshold',
      'ripside.logPath',
      'ripside.serverPath',
      'ripside.showFormatDiagnostics',
    ]);
    const serverPath = pkg.contributes.configuration.properties['ripside.serverPath'];
    assert.equal(serverPath.scope, 'machine');
    assert.match(serverPath.description, /\brs\.exe\b/);
    assert.match(serverPath.description, /\brs\b from PATH/);
  });

  it('keeps the C/AL language id and scope name', () => {
    const pkg = loadPackageJson();
    assert.equal(pkg.contributes.languages[0].id, 'cal');
    assert.equal(pkg.contributes.grammars[0].scopeName, 'source.cal');
  });

  it('keeps legacy prereviewcal names only in the repository URL and the legacy config activation', () => {
    const text = fs.readFileSync(PACKAGE_JSON_PATH, 'utf8');
    const legacy = text.split('\n').filter(line => /prereviewcal|PreReviewCAL|preReviewCAL/.test(line));
    assert.equal(legacy.length, 2);
    assert.deepEqual(
      legacy.filter(line => !/github\.com\/spesotskiy\/preReviewCAL|"workspaceContains:\.prereviewcal\.json"/.test(line)),
      [],
    );
  });
});

describe('NAV Sync check changes command', () => {
  const commandId = 'ripside.navSync.checkChanges';

  it('contributes the command with the aligned English title and a checklist icon', () => {
    const pkg = loadPackageJson();
    const command = pkg.contributes.commands.find(item => item.command === commandId);
    assert.ok(command, 'missing ripside.navSync.checkChanges');
    assert.equal(command.title, 'ripSide: NAV Sync: Check Changes');
    assert.equal(command.icon, '$(checklist)');
    assert.equal(command.category, undefined);
  });

  it('shows a visible button in the NAV Sync view title and is not hidden from the command palette', () => {
    const pkg = loadPackageJson();
    const entries = pkg.contributes.menus['view/title'].filter(item => item.command === commandId);
    assert.equal(entries.length, 1);
    assert.equal(entries[0].when, 'view == ripside.navSync');
    assert.equal(entries[0].group, 'navigation');
    const palette = pkg.contributes.menus.commandPalette || [];
    assert.equal(palette.some(item => item.command === commandId), false);
  });

  it('contributes selectWorkspace with the aligned English title, folder icon and no category', () => {
    const pkg = loadPackageJson();
    const command = pkg.contributes.commands.find(item => item.command === 'ripside.navSync.selectWorkspace');
    assert.ok(command, 'missing ripside.navSync.selectWorkspace');
    assert.equal(command.title, 'ripSide: NAV Sync: Select Workspace Folder…');
    assert.equal(command.icon, '$(folder-opened)');
    assert.equal(command.category, undefined);
  });

  it('keeps the command inside the NAV Sync view that activates the extension', () => {
    const pkg = loadPackageJson();
    assert.ok(pkg.contributes.views.scm.some(view => view.id === 'ripside.navSync'));
    assert.ok(pkg.activationEvents.includes('onView:ripside.navSync'));
  });
});
