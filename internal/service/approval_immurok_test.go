package service

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/cpave3/legato/internal/engine/sshsig"
	"github.com/cpave3/legato/internal/engine/store"
)

// immurok stands in for the key: an SSH agent that holds one key, as
// immurok's daemon serves the device.
type immurok struct {
	agent agent.Agent
	key   ssh.PublicKey
	id    string
}

func newImmurok(t *testing.T) *immurok {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return immurokHolding(t, private)
}

func immurokHolding(t *testing.T, private any) *immurok {
	t.Helper()
	ring := agent.NewKeyring()
	if err := ring.Add(agent.AddedKey{PrivateKey: private, Comment: "legato"}); err != nil {
		t.Fatal(err)
	}
	keys, err := ring.List()
	if err != nil {
		t.Fatal(err)
	}
	return &immurok{agent: ring, key: keys[0]}
}

// signIn is a touch: an SSH signature over message in namespace.
func (i *immurok) signIn(t *testing.T, namespace, message string) string {
	t.Helper()
	sig, err := i.agent.Sign(i.key, sshsig.SignedData(namespace, []byte(message)))
	if err != nil {
		t.Fatal(err)
	}
	blob := append([]byte("SSHSIG"), ssh.Marshal(struct {
		Version                            uint32
		PublicKey                          []byte
		Namespace, Reserved, HashAlgorithm string
		Signature                          []byte
	}{1, i.key.Marshal(), namespace, "", "sha512", ssh.Marshal(sig)})...)
	return base64.StdEncoding.EncodeToString(blob)
}

func (f devicesFixture) enrollImmurok(t *testing.T, i *immurok) Device {
	t.Helper()
	d, err := f.devices.Enroll(context.Background(), EnrollRequest{Name: "immurok", Kind: "immurok", PublicKey: string(ssh.MarshalAuthorizedKey(i.key))})
	if err != nil {
		t.Fatal(err)
	}
	i.id = d.ID
	return d
}

// touch signs an allow of an approval as the desktop app does.
func (f devicesFixture) touch(t *testing.T, i *immurok, approvalID, option string) *ApprovalSignature {
	t.Helper()
	return f.touchIn(t, i, "legato-approval@v1", approvalID, option)
}

func (f devicesFixture) touchIn(t *testing.T, i *immurok, namespace, approvalID, option string) *ApprovalSignature {
	t.Helper()
	c, err := f.devices.DecisionChallenge(context.Background(), approvalID, i.id)
	if err != nil {
		t.Fatal(err)
	}
	message := `{"challenge":"` + c.Challenge + `","device":"` + i.id + `","option":"` + option + `","request":` + string(c.Canonical) + `,"v":1}`
	return &ApprovalSignature{Device: i.id, Challenge: c.Challenge, Value: i.signIn(t, namespace, message)}
}

func (f devicesFixture) signedRequest(t *testing.T, key string, verified bool) Approval {
	t.Helper()
	f.approvals.RegisterResolver("immurok_test", acceptingResolver{})
	a, _, err := f.approvals.Submit(context.Background(), ApprovalInput{
		Source: "immurok_test", SourceKey: key, Title: "Deploy " + key, Signed: true, Verified: verified,
		Options: []ApprovalOption{{ID: "once", Label: "Allow once", Kind: ApprovalAllow}, {ID: "deny", Label: "Deny", Kind: ApprovalDeny}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return *a
}

func allowOnce(sig *ApprovalSignature) ApprovalDecision {
	return ApprovalDecision{Decision: ApprovalAllow, Option: "once", By: "desktop", Signature: sig}
}

func TestAnImmurokIsEnrolledListedAndRemovedLikeAnyDevice(t *testing.T) {
	t.Parallel()
	f := newDevicesFixture(t)
	ctx := context.Background()
	key := newImmurok(t)
	d := f.enrollImmurok(t, key)
	if d.Kind != "immurok" || d.Status != store.DeviceActive || d.SecurityLevel != ssh.FingerprintSHA256(key.key) {
		t.Fatalf("device = %+v", d)
	}
	if listed, err := f.devices.Devices(ctx); err != nil || len(listed) != 1 || listed[0].ID != d.ID {
		t.Fatalf("devices = %+v, %v", listed, err)
	}
	removal, err := f.devices.Remove(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.approvals.Decide(ctx, removal, ApprovalDecision{Decision: ApprovalAllow, Option: "allow", By: "web"}); !errors.Is(err, ErrApprovalNeedsSignature) {
		t.Fatalf("an unsigned removal: %v", err)
	}
	if _, err := f.approvals.Decide(ctx, removal, ApprovalDecision{Decision: ApprovalAllow, Option: "allow", By: "desktop", Signature: f.touch(t, key, removal, "allow")}); err != nil {
		t.Fatal(err)
	}
	if listed, _ := f.devices.Devices(ctx); len(listed) != 0 {
		t.Fatalf("still listed: %+v", listed)
	}
}

func TestALaterImmurokWaitsForASignedApprovalThatNamesItsKey(t *testing.T) {
	t.Parallel()
	f := newDevicesFixture(t)
	f.enroll(t, newPhone(t), "Pixel 9 Pro")
	key := newImmurok(t)
	d := f.enrollImmurok(t, key)
	if d.Status != store.DevicePending {
		t.Fatalf("device = %+v", d)
	}
	approval, err := f.approvals.Get(context.Background(), d.ApprovalID)
	if err != nil {
		t.Fatal(err)
	}
	if !approval.Signed || !strings.Contains(approval.Summary, ssh.FingerprintSHA256(key.key)) {
		t.Fatalf("approval = %+v", approval)
	}
}

func TestAKeyNoImmurokCanHoldIsNotEnrolled(t *testing.T) {
	t.Parallel()
	f := newDevicesFixture(t)
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	line := string(ssh.MarshalAuthorizedKey(newImmurok(t).key))
	for name, c := range map[string]struct{ line, want string }{
		"an Ed25519 key": {string(ssh.MarshalAuthorizedKey(immurokHolding(t, private).key)), "P-256"},
		"nothing":        {"", "does not read"},
		"two keys":       {line + line, "one SSH public key"},
	} {
		if _, err := f.devices.Enroll(context.Background(), EnrollRequest{Kind: "immurok", PublicKey: c.line}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

func TestATouchOfAnImmurokAllowsASignedApprovalAndIsRecorded(t *testing.T) {
	t.Parallel()
	f := newDevicesFixture(t)
	key := newImmurok(t)
	f.enrollImmurok(t, key)
	a := f.signedRequest(t, "a", false)
	decided, err := f.approvals.Decide(context.Background(), a.ID, allowOnce(f.touch(t, key, a.ID, "once")))
	if err != nil {
		t.Fatal(err)
	}
	if decided.Status != store.ApprovalApproved || decided.DecidedDevice != key.id {
		t.Fatalf("approval = %+v", decided)
	}
	// The signature says a touch, not whose: it never counts as verified.
	strict := f.signedRequest(t, "strict", true)
	if _, err := f.approvals.Decide(context.Background(), strict.ID, allowOnce(f.touch(t, key, strict.ID, "once"))); !errors.Is(err, ErrApprovalNeedsVerification) {
		t.Fatalf("an approval that wants verification: %v", err)
	}
}

func TestAnImmurokSignatureThatIsNotForThisDecisionIsRefused(t *testing.T) {
	t.Parallel()
	f := newDevicesFixture(t)
	key := newImmurok(t)
	f.enrollImmurok(t, key)
	ctx := context.Background()

	for name, sign := range map[string]func(a, other Approval) *ApprovalSignature{
		"for another approval": func(_, other Approval) *ApprovalSignature { return f.touch(t, key, other.ID, "once") },
		"for another option":   func(a, _ Approval) *ApprovalSignature { return f.touch(t, key, a.ID, "deny") },
		"in another namespace": func(a, _ Approval) *ApprovalSignature { return f.touchIn(t, key, "git", a.ID, "once") },
		"by a key not enrolled": func(a, _ Approval) *ApprovalSignature {
			stranger := newImmurok(t)
			stranger.id = key.id
			return f.touch(t, stranger, a.ID, "once")
		},
		"replayed after a refusal": func(a, _ Approval) *ApprovalSignature {
			sig := f.touch(t, key, a.ID, "once")
			spent := *sig
			spent.Value = f.touchIn(t, key, "git", a.ID, "once").Value
			if _, err := f.approvals.Decide(ctx, a.ID, allowOnce(&spent)); err == nil {
				t.Error("a wrong signature allowed")
			}
			return sig
		},
		"that is not one": func(a, _ Approval) *ApprovalSignature {
			sig := f.touch(t, key, a.ID, "once")
			sig.Value = "AAAA"
			return sig
		},
	} {
		a, other := f.signedRequest(t, name, false), f.signedRequest(t, name+"/other", false)
		if _, err := f.approvals.Decide(ctx, a.ID, allowOnce(sign(a, other))); err == nil {
			t.Errorf("a signature %s allowed the approval", name)
		}
		if now, err := f.approvals.Get(ctx, a.ID); err != nil || now.Status != store.ApprovalPending {
			t.Errorf("%s: approval = %+v, %v", name, now, err)
		}
	}
}
