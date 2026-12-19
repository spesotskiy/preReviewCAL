//! Zed extension for C/AL: starts the `prereviewcal lsp` language server.
//!
//! The server binary is resolved in this order:
//! 1. `lsp.prereviewcal.binary.path` from Zed settings;
//! 2. `prereviewcal` found in `PATH`;
//! 3. `lsp.prereviewcal.settings.download_url` (internal mirror, no auth headers);
//! 4. the matching asset of the latest GitHub release of `spesotskiy/preReviewCAL`.

use std::collections::HashMap;
use std::fs;

use zed_extension_api::{
    self as zed, settings::LspSettings, Architecture, DownloadedFileType, LanguageServerId,
    LanguageServerInstallationStatus, Os,
};

const LANGUAGE_SERVER_NAME: &str = "prereviewcal";
const DEFAULT_ARGUMENT: &str = "lsp";
const GITHUB_REPO: &str = "spesotskiy/preReviewCAL";
const CUSTOM_DOWNLOAD_DIR: &str = "prereviewcal-custom";

struct CalExtension {
    cached_binary_path: Option<String>,
}

impl CalExtension {
    /// Returns the path to a downloaded server binary, downloading it on first use.
    fn install_binary(
        &mut self,
        language_server_id: &LanguageServerId,
        download_url: Option<&str>,
    ) -> zed::Result<String> {
        if let Some(path) = self
            .cached_binary_path
            .as_ref()
            .filter(|path| is_file(path.as_str()))
        {
            return Ok(path.clone());
        }

        let result = match download_url {
            Some(url) => download_from_url(language_server_id, url),
            None => download_from_github(language_server_id),
        };

        match result {
            Ok(path) => {
                zed::set_language_server_installation_status(
                    language_server_id,
                    &LanguageServerInstallationStatus::None,
                );
                self.cached_binary_path = Some(path.clone());
                Ok(path)
            }
            Err(error) => {
                zed::set_language_server_installation_status(
                    language_server_id,
                    &LanguageServerInstallationStatus::Failed(error.clone()),
                );
                Err(error)
            }
        }
    }
}

impl zed::Extension for CalExtension {
    fn new() -> Self {
        Self {
            cached_binary_path: None,
        }
    }

    fn language_server_command(
        &mut self,
        language_server_id: &LanguageServerId,
        worktree: &zed::Worktree,
    ) -> zed::Result<zed::Command> {
        let settings = LspSettings::for_worktree(LANGUAGE_SERVER_NAME, worktree)?;
        let binary_settings = settings.binary.as_ref();

        let configured_path = binary_settings
            .and_then(|binary| binary.path.clone())
            .filter(|path| !path.is_empty());
        let command = match configured_path.or_else(|| worktree.which(LANGUAGE_SERVER_NAME)) {
            Some(path) => path,
            None => self.install_binary(language_server_id, download_url_setting(&settings))?,
        };

        let args = binary_settings
            .and_then(|binary| binary.arguments.clone())
            .unwrap_or_else(|| vec![DEFAULT_ARGUMENT.to_string()]);
        let env = command_env(
            worktree,
            binary_settings.and_then(|binary| binary.env.as_ref()),
        );

        Ok(zed::Command { command, args, env })
    }

    fn language_server_initialization_options(
        &mut self,
        _language_server_id: &LanguageServerId,
        worktree: &zed::Worktree,
    ) -> zed::Result<Option<zed::serde_json::Value>> {
        Ok(LspSettings::for_worktree(LANGUAGE_SERVER_NAME, worktree)?.initialization_options)
    }
}

/// Downloads the binary from an internal URL given in `lsp.prereviewcal.settings.download_url`.
/// The download is repeated once per Zed session because the URL is not versioned.
fn download_from_url(language_server_id: &LanguageServerId, url: &str) -> zed::Result<String> {
    let (os, _) = zed::current_platform();
    let is_windows = matches!(os, Os::Windows);
    let binary_name = if is_windows {
        "prereviewcal.exe"
    } else {
        "prereviewcal"
    };
    let binary_path = format!("{CUSTOM_DOWNLOAD_DIR}/{binary_name}");
    fs::create_dir_all(CUSTOM_DOWNLOAD_DIR)
        .map_err(|err| format!("failed to create directory {CUSTOM_DOWNLOAD_DIR}: {err}"))?;

    zed::set_language_server_installation_status(
        language_server_id,
        &LanguageServerInstallationStatus::Downloading,
    );
    zed::download_file(url, &binary_path, DownloadedFileType::Uncompressed)?;
    make_executable(is_windows, &binary_path)?;
    Ok(binary_path)
}

/// Downloads the release asset for the current platform into a per-version directory.
/// The release workflow publishes uncompressed binaries, so no archive extraction is needed.
fn download_from_github(language_server_id: &LanguageServerId) -> zed::Result<String> {
    let (os, arch) = zed::current_platform();
    let is_windows = matches!(os, Os::Windows);
    let asset_name = github_asset_name(os, arch)?;

    zed::set_language_server_installation_status(
        language_server_id,
        &LanguageServerInstallationStatus::CheckingForUpdate,
    );
    let release = zed::latest_github_release(
        GITHUB_REPO,
        zed::GithubReleaseOptions {
            require_assets: true,
            pre_release: false,
        },
    )?;
    let asset = release
        .assets
        .iter()
        .find(|asset| asset.name == asset_name)
        .ok_or_else(|| {
            format!(
                "release {} of {GITHUB_REPO} has no asset named {asset_name}",
                release.version
            )
        })?;

    let version_dir = format!("{LANGUAGE_SERVER_NAME}-{}", release.version);
    let binary_path = format!("{version_dir}/{asset_name}");
    if !is_file(&binary_path) {
        fs::create_dir_all(&version_dir)
            .map_err(|err| format!("failed to create directory {version_dir}: {err}"))?;
        zed::set_language_server_installation_status(
            language_server_id,
            &LanguageServerInstallationStatus::Downloading,
        );
        zed::download_file(
            &asset.download_url,
            &binary_path,
            DownloadedFileType::Uncompressed,
        )?;
    }
    make_executable(is_windows, &binary_path)?;
    Ok(binary_path)
}

/// Maps the platform to the asset name published by `.github/workflows/go.yml`.
fn github_asset_name(os: Os, arch: Architecture) -> zed::Result<&'static str> {
    match (os, arch) {
        (Os::Windows, Architecture::X8664) => Ok("prereviewcal.exe"),
        (Os::Linux, Architecture::X8664) => Ok("prereviewcal-linux-amd64"),
        _ => Err(
            "PreReviewCAL has no prebuilt binary for this OS and CPU architecture. \
             Build it from source (go build ./cmd/prereviewcal) and set \
             lsp.prereviewcal.binary.path in Zed settings."
                .to_string(),
        ),
    }
}

fn make_executable(is_windows: bool, path: &str) -> zed::Result<()> {
    if is_windows {
        Ok(())
    } else {
        zed::make_file_executable(path)
    }
}

fn is_file(path: &str) -> bool {
    fs::metadata(path).is_ok_and(|metadata| metadata.is_file())
}

fn download_url_setting(settings: &LspSettings) -> Option<&str> {
    settings
        .settings
        .as_ref()?
        .get("download_url")?
        .as_str()
        .filter(|url| !url.is_empty())
}

/// Shell environment of the worktree with `binary.env` entries applied on top.
fn command_env(
    worktree: &zed::Worktree,
    overrides: Option<&HashMap<String, String>>,
) -> zed::EnvVars {
    let mut env = worktree.shell_env();
    if let Some(overrides) = overrides {
        env.retain(|(key, _)| !overrides.contains_key(key));
        env.extend(
            overrides
                .iter()
                .map(|(key, value)| (key.clone(), value.clone())),
        );
    }
    env
}

zed::register_extension!(CalExtension);
