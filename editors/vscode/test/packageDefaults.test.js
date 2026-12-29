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

describe('NAV Sync check changes command', () => {
  const commandId = 'prereviewcal.navSync.checkChanges';

  it('contributes the command with the aligned English title and a checklist icon', () => {
    const pkg = loadPackageJson();
    const command = pkg.contributes.commands.find(item => item.command === commandId);
    assert.ok(command, 'missing prereviewcal.navSync.checkChanges');
    assert.equal(command.title, 'PreReviewCAL: NAV Sync: Check Changes');
    assert.equal(command.icon, '$(checklist)');
    assert.equal(command.category, undefined);
  });

  it('shows a visible button in the NAV Sync view title and is not hidden from the command palette', () => {
    const pkg = loadPackageJson();
    const entries = pkg.contributes.menus['view/title'].filter(item => item.command === commandId);
    assert.equal(entries.length, 1);
    assert.equal(entries[0].when, 'view == prereviewcal.navSync');
    assert.equal(entries[0].group, 'navigation');
    const palette = pkg.contributes.menus.commandPalette || [];
    assert.equal(palette.some(item => item.command === commandId), false);
  });

  it('contributes selectWorkspace with the aligned English title, folder icon and no category', () => {
    const pkg = loadPackageJson();
    const command = pkg.contributes.commands.find(item => item.command === 'prereviewcal.navSync.selectWorkspace');
    assert.ok(command, 'missing prereviewcal.navSync.selectWorkspace');
    assert.equal(command.title, 'PreReviewCAL: NAV Sync: Select Workspace Folder…');
    assert.equal(command.icon, '$(folder-opened)');
    assert.equal(command.category, undefined);
  });

  it('keeps the command inside the NAV Sync view that activates the extension', () => {
    const pkg = loadPackageJson();
    assert.ok(pkg.contributes.views.scm.some(view => view.id === 'prereviewcal.navSync'));
    assert.ok(pkg.activationEvents.includes('onView:prereviewcal.navSync'));
  });
});
