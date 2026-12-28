//! What the app keeps: the servers it paired with (address, name, pinned
//! certificate, and which of its keys each has enrolled) and the security
//! keys it holds, in one JSON file readable only by the person. A server's
//! token is not in that file: it is in the desktop's keyring.

use std::collections::BTreeMap;
use std::path::PathBuf;

use rand::RngCore;
use serde::{Deserialize, Serialize};

fn new_id(prefix: &str) -> String {
    let mut b = [0u8; 5];
    rand::rngs::OsRng.fill_bytes(&mut b);
    format!("{prefix}-{}", hex::encode(b))
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
pub struct Server {
    pub id: String,
    pub name: String,
    pub url: String,
    /// The certificate the server sealed when it paired, as PEM.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub ca_pem: Option<String>,
    /// The server's tint, as /api/meta last gave it.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub tint: Option<String>,
    /// The port of the server's design content origin, as /api/meta last
    /// gave it: its page may load design frames from there (LEG-773).
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub design_port: Option<u16>,
    /// The device each key is enrolled as on this server, by key ID.
    #[serde(default)]
    pub devices: BTreeMap<String, String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub theme_preference: Option<crate::theme::Preference>,
}

/// A key's credential, made once for the app's origin: a security key's,
/// or a Touch ID key's (see `touchid`).
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
pub struct Key {
    pub id: String,
    pub name: String,
    /// base64url
    pub credential_id: String,
    /// The authenticator data the key gave when it made the credential,
    /// base64url: what each server's enrollment carries.
    pub auth_data: String,
    /// A Touch ID key's Secure Enclave blob, base64url: the private key,
    /// wrapped so only this Mac's chip can use it, and only after a
    /// fingerprint. None for a security key.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub enclave: Option<String>,
    /// An immurok's SSH public key, base64 (see `immurok`). None for the
    /// others, whose credential it has none of.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub immurok: Option<String>,
}

impl Key {
    /// "touch-id", "immurok" or "security-key".
    pub fn kind(&self) -> &'static str {
        if self.is_touch_id() {
            "touch-id"
        } else if self.immurok.is_some() {
            "immurok"
        } else {
            "security-key"
        }
    }

    pub fn is_touch_id(&self) -> bool {
        self.enclave.is_some()
    }
}

/// What can sign now: the credentials (base64url) of the security keys
/// plugged in, whether Touch ID is set up, and the immuroks' keys.
#[derive(Debug, Clone, Default)]
pub struct Reach {
    pub plugged: Vec<String>,
    pub touch_id: bool,
    pub immurok: Vec<String>,
}

impl Reach {
    pub fn has(&self, key: &Key) -> bool {
        match &key.immurok {
            Some(public) => self.immurok.contains(public),
            None if key.is_touch_id() => self.touch_id,
            None => self.plugged.contains(&key.credential_id),
        }
    }

    /// The keys that can sign for server now, each with the device the
    /// server knows it as, the one to use first: Touch ID, then an immurok,
    /// then a security key, which may be plugged in and left there.
    pub fn signers(&self, keys: &[Key], server: &Server) -> Vec<(Key, String)> {
        let mut out: Vec<(Key, String)> =
            keys.iter().filter(|k| self.has(k)).filter_map(|k| server.devices.get(&k.id).map(|d| (k.clone(), d.clone()))).collect();
        out.sort_by_key(|(k, _)| match k.kind() {
            "touch-id" => 0,
            "immurok" => 1,
            _ => 2,
        });
        out
    }
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
pub struct State {
    #[serde(default, deserialize_with = "crate::theme::saved_theme")]
    pub app_theme: crate::theme::AppTheme,
    #[serde(default)]
    pub follow_server_theme: bool,
    #[serde(default)]
    pub servers: Vec<Server>,
    #[serde(default)]
    pub keys: Vec<Key>,
    /// Where a ticket the browser extension hands the app is imported.
    #[serde(default)]
    pub import_target: ImportTarget,
    /// Talking to the Reeve: the key's mode and the Reeve chosen.
    #[serde(default, skip_serializing_if = "VoiceSettings::is_default")]
    pub voice: VoiceSettings,
}

/// The person's choices about talking to the Reeve.
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
pub struct VoiceSettings {
    /// The instance ID of the Legato whose Reeve to talk to, when the person
    /// chose one ("The Reeve to talk to"): kept by ID, so a new address
    /// does not lose it.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub server: Option<String>,
    /// Listen while the key is held, and send when it is let go of.
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub hold_to_talk: bool,
    /// The person hid the widget: it shows only during a conversation.
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub widget_hidden: bool,
    /// The corner or edge of the screen the widget keeps to (`corner`
    /// before edges existed).
    #[serde(default, alias = "corner", skip_serializing_if = "Anchor::is_default")]
    pub anchor: Anchor,
    /// Where the person dropped the widget, from the edges it is anchored
    /// to; none is the default margin.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub offset: Option<Offset>,
    /// How the key is had on a Wayland desktop: grabbed through XWayland
    /// (the default) or asked of the desktop's portal. Read at start.
    #[serde(default, skip_serializing_if = "KeyBackend::is_default")]
    pub key_backend: KeyBackend,
    /// The grabbed key that talks, as the global-shortcut plugin reads it
    /// (`Ctrl+Alt+Space`); none is the default (voicekey::default_keys).
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub talk_key: Option<String>,
    /// The grabbed key that cancels.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub cancel_key: Option<String>,
    /// The screen the widget goes on; none is where the desktop puts it.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub screen: Option<ScreenId>,
}

/// A screen as the person chose it: its maker, model and connector, which
/// find it again when the screens change (`screens::find`).
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct ScreenId {
    #[serde(default)]
    pub maker: String,
    #[serde(default)]
    pub model: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub connector: Option<String>,
}

/// How the key that talks to the Reeve is had on a Wayland desktop.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum KeyBackend {
    /// `tauri-plugin-global-shortcut`, which grabs it through XWayland.
    #[default]
    Grab,
    /// The XDG desktop portal's GlobalShortcuts.
    Portal,
}

impl KeyBackend {
    fn is_default(&self) -> bool {
        *self == KeyBackend::default()
    }
}

/// A corner of the screen, or an edge with the widget centred on it.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum Anchor {
    #[default]
    BottomRight,
    BottomLeft,
    TopRight,
    TopLeft,
    Top,
    Bottom,
    Left,
    Right,
}

impl Anchor {
    fn is_default(&self) -> bool {
        *self == Anchor::default()
    }
}

/// How far the widget keeps from the edges it is anchored to, in logical
/// pixels: x from the left or right edge, y from the top or bottom. An axis
/// it is centred on has none.
#[derive(Debug, Clone, Copy, Default, PartialEq, Serialize, Deserialize)]
pub struct Offset {
    pub x: f64,
    pub y: f64,
}

impl VoiceSettings {
    fn is_default(&self) -> bool {
        self == &VoiceSettings::default()
    }
}

/// Where a ticket the browser extension hands the app is imported: the app
/// asks which server, or uses the server in front.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default, serde::Serialize, serde::Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum ImportTarget {
    #[default]
    Ask,
    Current,
}

/// Where tokens are kept: the desktop's keyring, or memory in tests.
pub trait Secrets: Send + Sync {
    fn get(&self, id: &str) -> Option<String>;
    fn set(&self, id: &str, token: &str) -> Result<(), String>;
    fn delete(&self, id: &str);
}

pub struct Store {
    path: PathBuf,
    secrets: Box<dyn Secrets>,
    pub state: State,
}

impl Store {
    /// Reads the file at path, or starts empty when there is none.
    pub fn open(path: PathBuf, secrets: Box<dyn Secrets>) -> Result<Store, String> {
        let state = match std::fs::read(&path) {
            Ok(bytes) => serde_json::from_slice(&bytes).map_err(|e| format!("{} does not read: {e}", path.display()))?,
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => State::default(),
            Err(e) => return Err(format!("{}: {e}", path.display())),
        };
        Ok(Store { path, secrets, state })
    }

    /// Writes the file whole, beside it first, then over it.
    pub fn save(&self) -> Result<(), String> {
        use std::io::Write;
        let fail = |e: std::io::Error| format!("{}: {e}", self.path.display());
        if let Some(dir) = self.path.parent() {
            std::fs::create_dir_all(dir).map_err(fail)?;
        }
        let tmp = self.path.with_extension("json.tmp");
        let mut options = std::fs::OpenOptions::new();
        options.write(true).create(true).truncate(true);
        #[cfg(unix)]
        {
            use std::os::unix::fs::OpenOptionsExt;
            options.mode(0o600);
        }
        let mut file = options.open(&tmp).map_err(fail)?;
        file.write_all(&serde_json::to_vec_pretty(&self.state).expect("state encodes")).map_err(fail)?;
        file.sync_all().map_err(fail)?;
        std::fs::rename(&tmp, &self.path).map_err(fail)
    }

    pub fn add_server(&mut self, name: &str, url: &str, ca_pem: Option<String>, token: &str) -> Result<Server, String> {
        let server = Server { id: new_id("s"), name: name.into(), url: url.trim_end_matches('/').into(), ca_pem, ..Default::default() };
        self.secrets.set(&server.id, token)?;
        self.state.servers.push(server.clone());
        Ok(server)
    }

    pub fn server(&self, id: &str) -> Option<&Server> {
        self.state.servers.iter().find(|s| s.id == id)
    }

    pub fn server_mut(&mut self, id: &str) -> Option<&mut Server> {
        self.state.servers.iter_mut().find(|s| s.id == id)
    }

    /// Puts the servers in the order of `ids`. An ID that names no server is
    /// ignored, and a server left out keeps its relative place after the rest.
    pub fn reorder_servers(&mut self, ids: &[String]) {
        let mut rest = std::mem::take(&mut self.state.servers);
        let mut ordered = Vec::with_capacity(rest.len());
        for id in ids {
            if let Some(i) = rest.iter().position(|s| &s.id == id) {
                ordered.push(rest.remove(i));
            }
        }
        ordered.extend(rest);
        self.state.servers = ordered;
    }

    pub fn token(&self, id: &str) -> Option<String> {
        self.secrets.get(id)
    }

    /// Forgets a server and its token.
    pub fn remove_server(&mut self, id: &str) -> Result<(), String> {
        self.state.servers.retain(|s| s.id != id);
        self.secrets.delete(id);
        Ok(())
    }

    pub fn add_key(&mut self, name: &str, credential_id: &str, auth_data: &str) -> Result<Key, String> {
        let key = Key { id: new_id("k"), name: name.into(), credential_id: credential_id.into(), auth_data: auth_data.into(), ..Key::default() };
        self.state.keys.push(key.clone());
        Ok(key)
    }

    pub fn add_touch_id_key(&mut self, name: &str, credential_id: &str, auth_data: &str, enclave: &str) -> Result<Key, String> {
        let key = Key { id: new_id("k"), name: name.into(), credential_id: credential_id.into(), auth_data: auth_data.into(), enclave: Some(enclave.into()), ..Key::default() };
        self.state.keys.push(key.clone());
        Ok(key)
    }

    /// Adds an immurok by its SSH public key, base64.
    pub fn add_immurok_key(&mut self, name: &str, public: &str) -> Result<Key, String> {
        if self.state.keys.iter().any(|k| k.immurok.as_deref() == Some(public)) {
            return Err("This immurok key is already added.".into());
        }
        let key = Key { id: new_id("k"), name: name.into(), immurok: Some(public.into()), ..Key::default() };
        self.state.keys.push(key.clone());
        Ok(key)
    }

    /// Forgets a key, and that any server enrolled it.
    pub fn remove_key(&mut self, id: &str) -> Result<(), String> {
        self.state.keys.retain(|k| k.id != id);
        for s in &mut self.state.servers {
            s.devices.remove(id);
        }
        Ok(())
    }
}

/// The desktop's keyring: the Secret Service on Linux, the Keychain on
/// macOS, the Credential Manager on Windows.
pub struct Keyring;

impl Secrets for Keyring {
    fn get(&self, id: &str) -> Option<String> {
        keyring::Entry::new("dev.legato.desktop", id).ok()?.get_password().ok()
    }

    fn set(&self, id: &str, token: &str) -> Result<(), String> {
        keyring::Entry::new("dev.legato.desktop", id)
            .and_then(|e| e.set_password(token))
            .map_err(|e| format!("the keyring would not keep the token: {e}"))
    }

    fn delete(&self, id: &str) {
        if let Ok(e) = keyring::Entry::new("dev.legato.desktop", id) {
            let _ = e.delete_credential();
        }
    }
}

#[cfg(test)]
pub(crate) mod tests {
    use super::*;
    use std::sync::{Arc, Mutex};

    #[derive(Clone, Default)]
    pub(crate) struct Memory(pub Arc<Mutex<BTreeMap<String, String>>>);

    impl Secrets for Memory {
        fn get(&self, id: &str) -> Option<String> {
            self.0.lock().unwrap().get(id).cloned()
        }
        fn set(&self, id: &str, token: &str) -> Result<(), String> {
            self.0.lock().unwrap().insert(id.into(), token.into());
            Ok(())
        }
        fn delete(&self, id: &str) {
            self.0.lock().unwrap().remove(id);
        }
    }

    fn open(dir: &tempfile::TempDir, secrets: &Memory) -> Store {
        Store::open(dir.path().join("legato-desktop.json"), Box::new(secrets.clone())).unwrap()
    }

    #[test]
    fn an_unknown_saved_theme_keeps_servers_and_other_preferences() {
        let (dir, secrets) = (tempfile::tempdir().unwrap(), Memory::default());
        let mut store = open(&dir, &secrets);
        let server = store.add_server("one", "https://one.local", None, "token").unwrap();
        store.state.import_target = ImportTarget::Current;
        store.save().unwrap();
        let path = dir.path().join("legato-desktop.json");
        let mut value: serde_json::Value = serde_json::from_slice(&std::fs::read(&path).unwrap()).unwrap();
        value["app_theme"] = serde_json::json!("future-theme");
        std::fs::write(&path, serde_json::to_vec(&value).unwrap()).unwrap();
        let reopened = open(&dir, &secrets);
        assert_eq!(reopened.state.app_theme, crate::theme::AppTheme::Legato);
        assert_eq!(reopened.state.servers, [server]);
        assert_eq!(reopened.state.import_target, ImportTarget::Current);
    }

    #[test]
    fn app_theme_defaults_to_legato_and_survives_restart() {
        let (dir, secrets) = (tempfile::tempdir().unwrap(), Memory::default());
        std::fs::write(dir.path().join("legato-desktop.json"), r#"{"servers":[],"keys":[]}"#).unwrap();
        let mut store = open(&dir, &secrets);
        assert_eq!(store.state.app_theme, crate::theme::AppTheme::Legato);
        for id in ["legato", "dracula", "ocular-light", "ocular-dark", "ocular-light-vivid", "ocular-dark-vivid"] {
            let theme = serde_json::from_value(serde_json::json!(id)).unwrap();
            store.state.app_theme = theme;
            store.save().unwrap();
            let saved: serde_json::Value = serde_json::from_slice(&std::fs::read(dir.path().join("legato-desktop.json")).unwrap()).unwrap();
            assert_eq!(saved["app_theme"], id);
            assert_eq!(open(&dir, &secrets).state.app_theme, theme);
        }
    }

    #[test]
    fn servers_and_keys_are_kept_across_opens() {
        let (dir, secrets) = (tempfile::tempdir().unwrap(), Memory::default());
        let mut store = open(&dir, &secrets);
        let s = store.add_server("erebus", "https://erebus.local:3080", Some("PEM".into()), "tok-1").unwrap();
        let k = store.add_key("YubiKey 1", "Y3JlZA", "YXV0aA").unwrap();
        store.server_mut(&s.id).unwrap().devices.insert(k.id.clone(), "dev-1".into());
        store.save().unwrap();

        let again = open(&dir, &secrets);
        assert_eq!(again.state, store.state);
        assert_eq!(again.token(&s.id).as_deref(), Some("tok-1"));
    }

    #[test]
    fn servers_keep_the_order_they_are_put_in() {
        let (dir, secrets) = (tempfile::tempdir().unwrap(), Memory::default());
        let mut store = open(&dir, &secrets);
        let a = store.add_server("a", "https://a.local", None, "t").unwrap();
        let b = store.add_server("b", "https://b.local", None, "t").unwrap();
        let c = store.add_server("c", "https://c.local", None, "t").unwrap();

        // An id the store does not know is ignored; one left out keeps its place at the end.
        store.reorder_servers(&[c.id.clone(), "s-gone".into(), a.id.clone()]);
        let ids = |s: &Store| s.state.servers.iter().map(|x| x.id.clone()).collect::<Vec<_>>();
        assert_eq!(ids(&store), [c.id.clone(), a.id.clone(), b.id.clone()]);

        store.save().unwrap();
        assert_eq!(ids(&open(&dir, &secrets)), ids(&store));
    }

    #[test]
    fn where_tickets_are_imported_is_asked_until_the_person_says_otherwise() {
        let (dir, secrets) = (tempfile::tempdir().unwrap(), Memory::default());
        // A file from before the setting existed.
        std::fs::write(dir.path().join("legato-desktop.json"), r#"{"servers":[],"keys":[]}"#).unwrap();
        let mut store = open(&dir, &secrets);
        assert_eq!(store.state.import_target, ImportTarget::Ask);

        store.state.import_target = ImportTarget::Current;
        store.save().unwrap();
        let text = std::fs::read_to_string(dir.path().join("legato-desktop.json")).unwrap();
        assert!(text.contains(r#""import_target": "current""#), "{text}");
        assert_eq!(open(&dir, &secrets).state.import_target, ImportTarget::Current);
    }

    #[test]
    fn the_voice_choices_are_kept_and_absent_until_made() {
        let (dir, secrets) = (tempfile::tempdir().unwrap(), Memory::default());
        let path = dir.path().join("legato-desktop.json");
        std::fs::write(&path, r#"{"servers":[],"keys":[]}"#).unwrap();
        let mut store = open(&dir, &secrets);
        assert_eq!(store.state.voice, VoiceSettings::default());
        store.save().unwrap();
        assert!(!std::fs::read_to_string(&path).unwrap().contains("voice"));

        store.state.voice = VoiceSettings { server: Some("inst-1".into()), hold_to_talk: true, widget_hidden: true, anchor: Anchor::Top, offset: Some(Offset { x: 0.0, y: 120.0 }), ..VoiceSettings::default() };
        store.save().unwrap();
        let text = std::fs::read_to_string(&path).unwrap();
        assert!(text.contains(r#""server": "inst-1""#), "{text}");
        assert!(text.contains(r#""anchor": "top""#), "{text}");
        assert_eq!(open(&dir, &secrets).state.voice, store.state.voice);
    }

    #[test]
    fn a_corner_saved_before_edges_existed_is_still_the_widgets_anchor() {
        let (dir, secrets) = (tempfile::tempdir().unwrap(), Memory::default());
        std::fs::write(dir.path().join("legato-desktop.json"), r#"{"servers":[],"keys":[],"voice":{"corner":"top-left"}}"#).unwrap();
        let store = open(&dir, &secrets);
        assert_eq!(store.state.voice.anchor, Anchor::TopLeft);
        assert_eq!(store.state.voice.offset, None);
    }

    #[test]
    fn the_key_is_grabbed_unless_the_portal_is_chosen_and_chosen_keys_are_kept() {
        let (dir, secrets) = (tempfile::tempdir().unwrap(), Memory::default());
        let mut store = open(&dir, &secrets);
        assert_eq!(store.state.voice.key_backend, KeyBackend::Grab);
        assert_eq!(store.state.voice.talk_key, None);
        store.add_server("erebus", "https://erebus.local:3080", None, "t").unwrap();
        store.save().unwrap();
        // The default is not written.
        assert!(!std::fs::read_to_string(dir.path().join("legato-desktop.json")).unwrap().contains("key_backend"));

        store.state.voice.key_backend = KeyBackend::Portal;
        store.state.voice.talk_key = Some("Ctrl+Alt+V".into());
        store.state.voice.cancel_key = Some("Ctrl+Alt+Shift+V".into());
        store.save().unwrap();
        let text = std::fs::read_to_string(dir.path().join("legato-desktop.json")).unwrap();
        assert!(text.contains(r#""key_backend":"portal""#) || text.contains(r#""key_backend": "portal""#), "{text}");
        let again = open(&dir, &secrets);
        assert_eq!(again.state.voice.key_backend, KeyBackend::Portal);
        assert_eq!(again.state.voice.talk_key.as_deref(), Some("Ctrl+Alt+V"));
        assert_eq!(again.state.voice.cancel_key.as_deref(), Some("Ctrl+Alt+Shift+V"));
    }

    #[test]
    fn the_widgets_screen_is_kept_by_maker_model_and_connector() {
        let (dir, secrets) = (tempfile::tempdir().unwrap(), Memory::default());
        let mut store = open(&dir, &secrets);
        assert_eq!(store.state.voice.screen, None);
        let lg = ScreenId { maker: "LG".into(), model: "27GL850".into(), connector: Some("HDMI-A-1".into()) };
        store.state.voice.screen = Some(lg.clone());
        store.save().unwrap();
        assert_eq!(open(&dir, &secrets).state.voice.screen, Some(lg));
    }

    #[test]
    fn a_token_is_kept_in_the_keyring_not_the_file() {
        let (dir, secrets) = (tempfile::tempdir().unwrap(), Memory::default());
        let mut store = open(&dir, &secrets);
        store.add_server("erebus", "https://erebus.local:3080", None, "secret-token-xyz").unwrap();
        store.save().unwrap();
        let text = std::fs::read_to_string(dir.path().join("legato-desktop.json")).unwrap();
        assert!(!text.contains("secret-token-xyz"));
    }

    #[cfg(unix)]
    #[test]
    fn the_file_is_readable_by_its_owner_only() {
        use std::os::unix::fs::PermissionsExt;
        let (dir, secrets) = (tempfile::tempdir().unwrap(), Memory::default());
        let mut store = open(&dir, &secrets);
        store.add_server("erebus", "https://erebus.local:3080", None, "t").unwrap();
        store.save().unwrap();
        let mode = std::fs::metadata(dir.path().join("legato-desktop.json")).unwrap().permissions().mode();
        assert_eq!(mode & 0o777, 0o600);
    }

    #[test]
    fn removing_a_server_forgets_its_token() {
        let (dir, secrets) = (tempfile::tempdir().unwrap(), Memory::default());
        let mut store = open(&dir, &secrets);
        let s = store.add_server("erebus", "https://erebus.local:3080", None, "t").unwrap();
        store.remove_server(&s.id).unwrap();
        assert!(store.server(&s.id).is_none());
        assert!(secrets.get(&s.id).is_none());
    }

    #[test]
    fn removing_a_key_forgets_where_it_was_enrolled() {
        let (dir, secrets) = (tempfile::tempdir().unwrap(), Memory::default());
        let mut store = open(&dir, &secrets);
        let s = store.add_server("erebus", "https://erebus.local:3080", None, "t").unwrap();
        let k = store.add_key("YubiKey 1", "Y3JlZA", "YXV0aA").unwrap();
        store.server_mut(&s.id).unwrap().devices.insert(k.id.clone(), "dev-1".into());
        store.remove_key(&k.id).unwrap();
        assert!(store.state.keys.is_empty());
        assert!(store.server(&s.id).unwrap().devices.is_empty());
    }

    #[test]
    fn a_touch_id_key_keeps_its_secure_enclave_blob_across_opens() {
        let (dir, secrets) = (tempfile::tempdir().unwrap(), Memory::default());
        let mut store = open(&dir, &secrets);
        let k = store.add_touch_id_key("Touch ID", "Y3JlZA", "YXV0aA", "YmxvYg").unwrap();
        store.save().unwrap();

        let again = open(&dir, &secrets);
        let kept = again.state.keys.iter().find(|x| x.id == k.id).unwrap();
        assert_eq!(kept.enclave.as_deref(), Some("YmxvYg"));
        assert!(kept.is_touch_id());
    }

    #[test]
    fn an_immurok_key_is_kept_once_across_opens() {
        let (dir, secrets) = (tempfile::tempdir().unwrap(), Memory::default());
        let mut store = open(&dir, &secrets);
        store.add_immurok_key("immurok", "QUFBQQ==").unwrap();
        assert!(store.add_immurok_key("again", "QUFBQQ==").is_err());
        store.save().unwrap();

        let kept = open(&dir, &secrets).state.keys;
        assert_eq!(kept.len(), 1);
        assert_eq!((kept[0].kind(), kept[0].immurok.as_deref()), ("immurok", Some("QUFBQQ==")));
    }

    #[test]
    fn the_keys_in_reach_that_a_server_knows_can_sign_there_an_immurok_before_a_plugged_in_key() {
        let (dir, secrets) = (tempfile::tempdir().unwrap(), Memory::default());
        let mut store = open(&dir, &secrets);
        let id = store.add_server("erebus", "https://erebus.local:3080", None, "t").unwrap().id;
        let yubikey = store.add_key("YubiKey", "Y3JlZA", "YXV0aA").unwrap();
        let immurok = store.add_immurok_key("immurok", "QUFBQQ==").unwrap();
        let elsewhere = store.add_immurok_key("not enrolled here", "QkJCQg==").unwrap();
        let server = store.server_mut(&id).unwrap();
        server.devices.insert(yubikey.id.clone(), "dev-y".into());
        server.devices.insert(immurok.id.clone(), "dev-i".into());
        let server = store.server(&id).unwrap();
        let signers = |reach: &Reach| -> Vec<String> { reach.signers(&store.state.keys, server).into_iter().map(|(_, d)| d).collect() };

        let all = Reach { plugged: vec!["Y3JlZA".into()], touch_id: false, immurok: vec!["QUFBQQ==".into(), elsewhere.immurok.clone().unwrap()] };
        assert_eq!(signers(&all), ["dev-i", "dev-y"]);
        assert_eq!(signers(&Reach { immurok: vec![], ..all.clone() }), ["dev-y"]);
        assert!(signers(&Reach::default()).is_empty());
    }

    // A state file saved before Touch ID keys existed.
    #[test]
    fn a_key_saved_without_a_blob_is_a_security_key() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("legato-desktop.json");
        std::fs::write(&path, r#"{"servers":[],"keys":[{"id":"k-1","name":"YubiKey","credential_id":"Y3JlZA","auth_data":"YXV0aA"}]}"#).unwrap();
        let store = Store::open(path, Box::new(Memory::default())).unwrap();
        assert!(!store.state.keys[0].is_touch_id());
    }

    #[test]
    fn ids_are_distinct() {
        let (dir, secrets) = (tempfile::tempdir().unwrap(), Memory::default());
        let mut store = open(&dir, &secrets);
        let a = store.add_server("a", "https://a.local", None, "t").unwrap();
        let b = store.add_server("b", "https://b.local", None, "t").unwrap();
        assert_ne!(a.id, b.id);
    }
}
