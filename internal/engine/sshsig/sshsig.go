// Package sshsig checks SSH signatures over arbitrary data (OpenSSH's
// PROTOCOL.sshsig, what ssh-keygen -Y sign makes), knowing nothing of what
// was signed. Making one needs only an SSH agent: the agent signs
// SignedData.
package sshsig

import (
	"bytes"
	"crypto/sha512"
	"errors"
	"fmt"

	"golang.org/x/crypto/ssh"
)

const (
	magic = "SSHSIG"
	// hashAlgorithm is the only message hash taken: ssh-keygen's default.
	hashAlgorithm = "sha512"
)

// envelope is a signature after its magic.
type envelope struct {
	Version       uint32
	PublicKey     []byte
	Namespace     string
	Reserved      string
	HashAlgorithm string
	Signature     []byte
}

// SignedData is what the key signs for message in namespace.
func SignedData(namespace string, message []byte) []byte {
	sum := sha512.Sum512(message)
	return append([]byte(magic), ssh.Marshal(struct {
		Namespace, Reserved, HashAlgorithm string
		Hash                               []byte
	}{namespace, "", hashAlgorithm, sum[:]})...)
}

// Verify checks a signature (the bytes inside the armor) over message in
// namespace, and returns the key that made it. Whether that key is one to
// trust is the caller's to say.
func Verify(blob []byte, namespace string, message []byte) (ssh.PublicKey, error) {
	rest, ok := bytes.CutPrefix(blob, []byte(magic))
	if !ok {
		return nil, errors.New("the SSH signature does not read")
	}
	var e envelope
	if err := ssh.Unmarshal(rest, &e); err != nil {
		return nil, fmt.Errorf("the SSH signature does not read: %w", err)
	}
	if e.Version != 1 {
		return nil, fmt.Errorf("the SSH signature has version %d, not 1", e.Version)
	}
	if e.Namespace != namespace {
		return nil, fmt.Errorf("the SSH signature is for the namespace %q, not %q", e.Namespace, namespace)
	}
	if e.HashAlgorithm != hashAlgorithm {
		return nil, fmt.Errorf("the SSH signature hashes with %q, not %q", e.HashAlgorithm, hashAlgorithm)
	}
	key, err := ssh.ParsePublicKey(e.PublicKey)
	if err != nil {
		return nil, fmt.Errorf("the SSH signature's key does not read: %w", err)
	}
	var sig ssh.Signature
	if err := ssh.Unmarshal(e.Signature, &sig); err != nil {
		return nil, fmt.Errorf("the SSH signature does not read: %w", err)
	}
	if err := key.Verify(SignedData(namespace, message), &sig); err != nil {
		return nil, fmt.Errorf("the SSH signature does not verify: %w", err)
	}
	return key, nil
}
