//! Legato's desktop app: every Legato server in one window, each paired by a
//! four-word phrase with its certificate pinned, and approvals signed with a
//! security key. The window itself is in `shell`; the rest is testable alone.

pub mod pairing;
pub mod pin;
pub mod pagetrust;
pub mod store;
pub mod theme;
pub mod webauthn;
pub mod app;
pub mod fido;
pub mod legato;
pub mod discovery;
pub mod updates;
pub mod touchid;
pub mod immurok;
pub mod systrust;
pub mod bridge;
pub mod voice;
pub mod applink;
pub mod workers;
pub mod oauthreceiver;
pub mod links;
pub mod voicekey;
pub mod voiceproto;
pub mod voicemain;
pub mod voiceclient;
pub mod voicewidget;
pub mod screens;
pub mod widgetapprovals;
pub mod widgetitems;
pub mod hostline;
pub mod lifecycle;
pub mod tray;
#[cfg(target_os = "linux")]
pub mod voicekey_portal;
#[cfg(target_os = "linux")]
pub mod wloutputs;
