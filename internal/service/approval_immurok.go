package service

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"

	"golang.org/x/crypto/ssh"

	"github.com/cpave3/legato/internal/engine/sshsig"
	"github.com/cpave3/legato/internal/engine/store"
)

// An immurok is a Bluetooth fingerprint key with no WebAuthn: it signs only
// as an SSH agent, with P-256 keys it holds. The desktop app asks it for an
// SSH signature over the message a phone signs, in a namespace of Legato's
// own, so nothing the key signs elsewhere (a git push, a commit) is a
// decision.
//
// Its signature does not say whether the fingerprint was read for it: the
// key signs again without a touch for a while after one. So it counts as
// presence, never as verified.

// KindImmurok is the kind of an immurok device.
const KindImmurok = "immurok"

const immurokNamespace = "legato-approval@v1"

// immurokDevice reads an immurok's public key, as an authorized_keys line
// gives it. As with a passkey, nothing attests that a device holds it.
func immurokDevice(line string) (Device, error) {
	key, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil || len(rest) > 0 {
		return Device{}, errors.New("the immurok's key does not read: it is one SSH public key")
	}
	if key.Type() != ssh.KeyAlgoECDSA256 {
		return Device{}, fmt.Errorf("the key is %s; an immurok's is ECDSA P-256", key.Type())
	}
	return Device{Kind: KindImmurok, PublicKey: key.Marshal(), SecurityLevel: ssh.FingerprintSHA256(key)}, nil
}

// verifyImmurok checks a signature (base64) over msg by an enrolled immurok.
func verifyImmurok(device *store.ApprovalDevice, msg []byte, value string) error {
	blob, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return errors.New("the signature does not read")
	}
	key, err := sshsig.Verify(blob, immurokNamespace, msg)
	if err != nil {
		return err
	}
	if !bytes.Equal(key.Marshal(), device.PublicKey) {
		return errors.New("the signature is by another key than the device's")
	}
	return nil
}
