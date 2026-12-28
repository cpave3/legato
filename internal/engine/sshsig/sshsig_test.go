package sshsig

import (
	"bytes"
	"encoding/pem"
	"os"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

const namespace = "legato-approval@v1"

// recorded is a signature ssh-keygen -Y sign made over "the message", in
// namespace, and the public key it was made with.
func recorded(t *testing.T) ([]byte, ssh.PublicKey) {
	t.Helper()
	armored, err := os.ReadFile("testdata/ssh-keygen.sig")
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(armored)
	if block == nil {
		t.Fatal("the recorded signature is not armored")
	}
	line, err := os.ReadFile("testdata/key.pub")
	if err != nil {
		t.Fatal(err)
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey(line)
	if err != nil {
		t.Fatal(err)
	}
	return block.Bytes, key
}

func TestASignatureSSHKeygenMadeVerifies(t *testing.T) {
	t.Parallel()
	blob, key := recorded(t)
	signer, err := Verify(blob, namespace, []byte("the message"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(signer.Marshal(), key.Marshal()) {
		t.Fatal("Verify named another key than the one that signed")
	}
}

func TestASignatureThatIsNotOverThisIsRefused(t *testing.T) {
	t.Parallel()
	blob, _ := recorded(t)
	flipped := bytes.Clone(blob)
	flipped[len(flipped)-1] ^= 1
	for name, c := range map[string]struct {
		blob               []byte
		namespace, message string
		want               string
	}{
		"another message":   {blob, namespace, "the massage", "does not verify"},
		"another namespace": {blob, "git", "the message", "namespace"},
		"a changed byte":    {flipped, namespace, "the message", "does not verify"},
		"trailing bytes":    {append(bytes.Clone(blob), 0), namespace, "the message", "does not read"},
		"cut short":         {blob[:40], namespace, "the message", "does not read"},
		"nothing":           {nil, namespace, "the message", "does not read"},
	} {
		if _, err := Verify(c.blob, c.namespace, []byte(c.message)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}
