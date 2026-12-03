//! What a server's page does when WebKit refuses one of its own loads (a
//! design frame on the content origin, an image, a fetch) for its
//! certificate. WebKit tells the page's TLS handler about the main page
//! only; a frame it refuses never loads and says nothing. On Linux the
//! app hears of each refused load from the load itself (`make_server_view`)
//! and asks here: the certificate is allowed for that load's host when the
//! pin trusts it for that host, and never otherwise.

use std::collections::HashSet;

use crate::pin::Pin;

#[derive(Debug, PartialEq, Eq)]
pub enum Refused {
    /// The pin does not trust the certificate for this host: the load stays
    /// refused.
    Refuse,
    /// Allow the certificate for host. reload: load the page again, so what
    /// was refused loads; false when this host and certificate were allowed
    /// before, so a load WebKit keeps refusing never reloads the page for
    /// ever.
    Allow { host: String, reload: bool },
}

pub struct PageTrust {
    pin: Option<Pin>,
    allowed: HashSet<(String, Vec<u8>)>,
}

impl PageTrust {
    pub fn new(pin: Option<Pin>) -> PageTrust {
        PageTrust { pin, allowed: HashSet::new() }
    }

    /// A load of the page's, to uri, refused for the certificate leaf.
    pub fn load_refused(&mut self, uri: &str, leaf: &[u8]) -> Refused {
        let Some(pin) = &self.pin else { return Refused::Refuse };
        let Some(host) = reqwest::Url::parse(uri).ok().and_then(|u| u.host_str().map(String::from)) else {
            return Refused::Refuse;
        };
        if !pin.trusts(leaf, &host) {
            return Refused::Refuse;
        }
        let reload = self.allowed.insert((host.clone(), leaf.to_vec()));
        Refused::Allow { host, reload }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::pin::tests::ca;

    #[test]
    fn a_frame_on_the_content_origin_with_a_certificate_the_pin_issued_is_allowed_and_the_page_reloads() {
        let ca = ca();
        let mut trust = PageTrust::new(Some(Pin::from_pem(&ca.cert.pem()).unwrap()));
        let leaf = ca.issue(&["localhost", "127.0.0.1"]);
        assert_eq!(
            trust.load_refused("https://127.0.0.1:3081/r/dr-0123/index.html", leaf.der()),
            Refused::Allow { host: "127.0.0.1".into(), reload: true }
        );
    }

    #[test]
    fn a_load_refused_again_after_its_allowance_does_not_reload_the_page_again() {
        let ca = ca();
        let mut trust = PageTrust::new(Some(Pin::from_pem(&ca.cert.pem()).unwrap()));
        let leaf = ca.issue(&["erebus.local"]);
        trust.load_refused("https://erebus.local:3081/r/a.html", leaf.der());
        assert_eq!(
            trust.load_refused("https://erebus.local:3081/r/b.html", leaf.der()),
            Refused::Allow { host: "erebus.local".into(), reload: false }
        );
    }

    #[test]
    fn a_certificate_the_pin_does_not_trust_stays_refused() {
        let (ours, theirs) = (ca(), ca());
        let mut trust = PageTrust::new(Some(Pin::from_pem(&ours.cert.pem()).unwrap()));
        assert_eq!(trust.load_refused("https://localhost:3081/r/a.html", theirs.issue(&["localhost"]).der()), Refused::Refuse);
    }

    #[test]
    fn a_certificate_for_another_host_stays_refused() {
        let ca = ca();
        let mut trust = PageTrust::new(Some(Pin::from_pem(&ca.cert.pem()).unwrap()));
        assert_eq!(trust.load_refused("https://elsewhere.test:3081/r/a.html", ca.issue(&["localhost"]).der()), Refused::Refuse);
    }

    #[test]
    fn a_server_with_no_pin_trusts_nothing() {
        let ca = ca();
        let mut trust = PageTrust::new(None);
        assert_eq!(trust.load_refused("https://localhost:3081/r/a.html", ca.issue(&["localhost"]).der()), Refused::Refuse);
    }
}
