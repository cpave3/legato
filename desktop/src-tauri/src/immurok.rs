//! An immurok as a signer: a Bluetooth fingerprint key with no FIDO2. Its
//! own software serves it as an SSH agent, on a socket of its own, so the app
//! asks for an SSH signature (OpenSSH's PROTOCOL.sshsig) over a decision's
//! message, as `ssh-keygen -Y sign` would. Legato checks it in
//! internal/engine/sshsig.

use std::path::PathBuf;
use std::time::Duration;

use base64::engine::general_purpose::STANDARD;
use base64::Engine;
use serde::Serialize;
use sha2::{Digest, Sha256, Sha512};

/// The namespace of a decision's signature (approval_immurok.go): a
/// signature the key makes for anything else is no decision.
pub const NAMESPACE: &str = "legato-approval@v1";
/// The namespace of the touch asked for when a key is added.
pub const ADD_NAMESPACE: &str = "legato-add-key@v1";

/// The one type of key an immurok holds.
const ECDSA: &[u8] = b"ecdsa-sha2-nistp256";

/// A key on the immurok.
#[derive(Debug, Clone, PartialEq, Serialize)]
pub struct Held {
    pub name: String,
    /// The public key, as an authorized_keys line has it (base64).
    pub key: String,
    /// As `ssh-keygen -l` prints it.
    pub fingerprint: String,
}

/// Where the immurok's software listens: a system service on Linux, the
/// person's own app on a Mac.
pub fn socket() -> PathBuf {
    if let Some(path) = std::env::var_os("IMMUROK_AGENT_SOCKET").filter(|p| !p.is_empty()) {
        return path.into();
    }
    if cfg!(target_os = "macos") {
        return dirs::home_dir().unwrap_or_default().join(".immurok/agent.sock");
    }
    "/run/immurok/agent.sock".into()
}

/// The public key as an authorized_keys line, which Legato enrolls.
pub fn public_line(key: &str) -> String {
    format!("{} {key}", String::from_utf8_lossy(ECDSA))
}

/// What a server said when it refused to enroll an immurok, and what to do
/// when it is a Legato from before them.
pub fn explain_enrolment(said: &str) -> String {
    if said.contains("immurok\" cannot enroll") {
        return format!("{said}. This server runs a Legato that knows no immurok: update it.");
    }
    said.to_string()
}

fn put(out: &mut Vec<u8>, bytes: &[u8]) {
    out.extend((bytes.len() as u32).to_be_bytes());
    out.extend(bytes);
}

/// Takes one SSH string off the front of data.
fn take<'a>(data: &mut &'a [u8]) -> Option<&'a [u8]> {
    let (len, rest) = data.split_first_chunk::<4>()?;
    let len = u32::from_be_bytes(*len) as usize;
    let (string, rest) = (rest.get(..len)?, rest.get(len..)?);
    *data = rest;
    Some(string)
}

/// What the key signs for message in namespace.
fn signed_data(namespace: &str, message: &[u8]) -> Vec<u8> {
    let mut out = b"SSHSIG".to_vec();
    put(&mut out, namespace.as_bytes());
    put(&mut out, b"");
    put(&mut out, b"sha512");
    put(&mut out, &Sha512::digest(message));
    out
}

/// The whole signature, with the key and namespace it was made with.
fn envelope(key: &[u8], namespace: &str, signature: &[u8]) -> Vec<u8> {
    let mut out = b"SSHSIG".to_vec();
    out.extend(1u32.to_be_bytes());
    put(&mut out, key);
    put(&mut out, namespace.as_bytes());
    put(&mut out, b"");
    put(&mut out, b"sha512");
    put(&mut out, signature);
    out
}

// SSH agent messages (draft-miller-ssh-agent).
const REQUEST_IDENTITIES: u8 = 11;
const IDENTITIES_ANSWER: u8 = 12;
const SIGN_REQUEST: u8 = 13;
const SIGN_RESPONSE: u8 = 14;

/// Listing keys needs nothing from the person, or the device.
const LISTING: Duration = Duration::from_secs(3);
/// The immurok's software gives up on a touch after 50 seconds, or 65 with
/// contrib/immurok's patch.
const TOUCH: Duration = Duration::from_secs(75);

#[cfg(unix)]
mod agent {
    use std::io::{Read, Write};
    use std::os::unix::net::UnixStream;
    use std::path::Path;
    use std::time::Duration;

    /// The largest answer read.
    const LARGEST: usize = 256 * 1024;

    pub fn ask(socket: &Path, request: &[u8], within: Duration) -> Result<Vec<u8>, String> {
        let mut stream = UnixStream::connect(socket)
            .map_err(|e| format!("The immurok's software does not answer at {}: {e}. Is it installed and running?", socket.display()))?;
        let failed = |e: std::io::Error| match e.kind() {
            std::io::ErrorKind::WouldBlock | std::io::ErrorKind::TimedOut => "The immurok was not touched in time.".to_string(),
            _ => format!("The immurok's software stopped answering: {e}"),
        };
        stream.set_read_timeout(Some(within)).map_err(failed)?;
        stream.set_write_timeout(Some(within)).map_err(failed)?;
        let mut framed = (request.len() as u32).to_be_bytes().to_vec();
        framed.extend(request);
        stream.write_all(&framed).map_err(failed)?;
        let mut len = [0u8; 4];
        stream.read_exact(&mut len).map_err(failed)?;
        let len = u32::from_be_bytes(len) as usize;
        if len > LARGEST {
            return Err("The immurok's software gave an answer too long to be one.".into());
        }
        let mut answer = vec![0u8; len];
        stream.read_exact(&mut answer).map_err(failed)?;
        Ok(answer)
    }
}

#[cfg(not(unix))]
mod agent {
    pub fn ask(_socket: &std::path::Path, _request: &[u8], _within: std::time::Duration) -> Result<Vec<u8>, String> {
        Err("Signing with an immurok works on Linux and on a Mac.".into())
    }
}

/// The P-256 keys on the immurok. Asking needs no touch.
pub fn keys(socket: &std::path::Path) -> Result<Vec<Held>, String> {
    let answer = agent::ask(socket, &[REQUEST_IDENTITIES], LISTING)?;
    let unread = "The immurok's software gave a list of keys that does not read.";
    let Some((&IDENTITIES_ANSWER, rest)) = answer.split_first() else { return Err(unread.into()) };
    let (count, mut rest) = rest.split_first_chunk::<4>().ok_or(unread)?;
    let mut held = Vec::new();
    for _ in 0..u32::from_be_bytes(*count) {
        let (blob, name) = (take(&mut rest).ok_or(unread)?, take(&mut rest).ok_or(unread)?);
        if take(&mut &blob[..]) != Some(ECDSA) {
            continue;
        }
        held.push(Held {
            name: String::from_utf8_lossy(name).into_owned(),
            key: STANDARD.encode(blob),
            fingerprint: format!("SHA256:{}", base64::engine::general_purpose::STANDARD_NO_PAD.encode(Sha256::digest(blob))),
        });
    }
    Ok(held)
}

/// Signs message in namespace with one of the immurok's keys: a touch.
pub fn sign(socket: &std::path::Path, key: &str, namespace: &str, message: &[u8]) -> Result<Vec<u8>, String> {
    let blob = STANDARD.decode(key).map_err(|e| e.to_string())?;
    let mut request = vec![SIGN_REQUEST];
    put(&mut request, &blob);
    put(&mut request, &signed_data(namespace, message));
    request.extend(0u32.to_be_bytes());
    let answer = agent::ask(socket, &request, TOUCH)?;
    let signature = match answer.split_first() {
        Some((&SIGN_RESPONSE, mut rest)) => take(&mut rest),
        _ => return Err("The immurok did not sign: it was not touched in time, did not know the finger, or is out of reach.".into()),
    };
    Ok(envelope(&blob, namespace, signature.ok_or("The immurok gave a signature that does not read.")?))
}

#[cfg(all(test, unix))]
pub(crate) mod tests {
    use super::*;
    use p256::ecdsa::signature::Signer;
    use p256::ecdsa::{Signature, SigningKey};
    use std::io::{Read, Write};
    use std::os::unix::net::UnixListener;

    /// The immurok's software, holding one key: what it is asked to sign, it
    /// signs, as the device does after a touch; or refuses, as it does for a
    /// key it does not hold.
    pub(crate) struct Software {
        dir: tempfile::TempDir,
        pub key: SigningKey,
    }

    fn mpint(scalar: &[u8]) -> Vec<u8> {
        let trimmed: Vec<u8> = scalar.iter().copied().skip_while(|b| *b == 0).collect();
        let mut out = if trimmed.first().is_some_and(|b| b & 0x80 != 0) { vec![0] } else { vec![] };
        out.extend(trimmed);
        out
    }

    impl Software {
        pub(crate) fn start(touched: bool) -> Software {
            let software = Software { dir: tempfile::tempdir().unwrap(), key: SigningKey::from_slice(&[7u8; 32]).unwrap() };
            let listener = UnixListener::bind(software.socket()).unwrap();
            let (key, blob) = (software.key.clone(), software.blob());
            std::thread::spawn(move || {
                for stream in listener.incoming() {
                    let mut stream = stream.unwrap();
                    let mut len = [0u8; 4];
                    if stream.read_exact(&mut len).is_err() {
                        continue;
                    }
                    let mut request = vec![0u8; u32::from_be_bytes(len) as usize];
                    stream.read_exact(&mut request).unwrap();
                    let mut answer = Vec::new();
                    match request[0] {
                        11 => {
                            answer.push(12);
                            answer.extend(2u32.to_be_bytes());
                            let mut other = Vec::new();
                            put(&mut other, b"ssh-ed25519");
                            put(&mut other, &[1; 32]);
                            put(&mut answer, &other);
                            put(&mut answer, b"not an immurok's");
                            put(&mut answer, &blob);
                            put(&mut answer, b"legato");
                        }
                        13 if touched && take(&mut &request[1..]) == Some(&blob[..]) => {
                            let mut rest = &request[1 + 4 + blob.len()..];
                            let signature: Signature = key.sign(take(&mut rest).unwrap());
                            let (r, s) = signature.split_bytes();
                            let mut scalars = Vec::new();
                            put(&mut scalars, &mpint(&r));
                            put(&mut scalars, &mpint(&s));
                            let mut made = Vec::new();
                            put(&mut made, b"ecdsa-sha2-nistp256");
                            put(&mut made, &scalars);
                            answer.push(14);
                            put(&mut answer, &made);
                        }
                        _ => answer.push(5),
                    }
                    stream.write_all(&(answer.len() as u32).to_be_bytes()).unwrap();
                    stream.write_all(&answer).unwrap();
                }
            });
            software
        }

        pub(crate) fn socket(&self) -> PathBuf {
            self.dir.path().join("agent.sock")
        }

        fn blob(&self) -> Vec<u8> {
            let mut out = Vec::new();
            put(&mut out, b"ecdsa-sha2-nistp256");
            put(&mut out, b"nistp256");
            put(&mut out, self.key.verifying_key().to_encoded_point(false).as_bytes());
            out
        }
    }

    #[test]
    fn it_lists_the_p256_keys_on_the_immurok() {
        let software = Software::start(true);
        let held = keys(&software.socket()).unwrap();
        assert_eq!(held.len(), 1, "an Ed25519 key is none of an immurok's");
        assert_eq!(held[0].name, "legato");
        assert!(held[0].fingerprint.starts_with("SHA256:"));
    }

    // internal/engine/sshsig's TestASignatureTheDesktopAppMadeVerifies checks
    // these bytes through Legato's own checks.
    #[test]
    fn the_recorded_immurok_signature_is_what_the_app_builds() {
        let software = Software::start(true);
        let key = keys(&software.socket()).unwrap().remove(0);
        let message = crate::webauthn::signed_message("ch4l", "dev-1", "once", r#"{"approval":"ap-1","v":1}"#);
        let signature = sign(&software.socket(), &key.key, NAMESPACE, message.as_bytes()).unwrap();
        let built = serde_json::json!({
            "public_key": public_line(&key.key), "fingerprint": key.fingerprint,
            "message": message, "signature": STANDARD.encode(signature),
        });
        let path = concat!(env!("CARGO_MANIFEST_DIR"), "/tests/fixtures/immurok.json");
        if std::env::var_os("LEGATO_UPDATE_FIXTURES").is_some() {
            std::fs::write(path, serde_json::to_string_pretty(&built).unwrap() + "\n").unwrap();
        }
        let recorded: serde_json::Value = serde_json::from_slice(&std::fs::read(path).expect("no recording: run with LEGATO_UPDATE_FIXTURES=1")).unwrap();
        assert_eq!(recorded, built, "the app builds other bytes than recorded: run with LEGATO_UPDATE_FIXTURES=1, then go test ./internal/engine/sshsig");
    }

    #[test]
    fn a_touch_that_never_comes_and_software_that_is_not_there_say_so() {
        let software = Software::start(false);
        let key = keys(&software.socket()).unwrap().remove(0);
        let refused = sign(&software.socket(), &key.key, NAMESPACE, b"m").unwrap_err();
        assert!(refused.contains("not touched"), "{refused}");
        let stranger = STANDARD.encode(b"another key");
        assert!(sign(&Software::start(true).socket(), &stranger, NAMESPACE, b"m").is_err(), "a key the immurok does not hold signed");
        let absent = keys(std::path::Path::new("/nonexistent/agent.sock")).unwrap_err();
        assert!(absent.contains("installed and running"), "{absent}");
    }
}
