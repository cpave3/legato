package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/cpave3/legato/internal/engine/credential"
	"github.com/cpave3/legato/internal/engine/store"
	"golang.org/x/crypto/ssh"
)

// SessionEnvProvider gives an agent session the environment its credential
// channels need: placeholder keys and the proxy's address, and the session's
// own SSH agent socket.
type SessionEnvProvider interface {
	SessionEnv(ctx context.Context, taskID, executionID string) (map[string]string, error)
}

// sessionPreparer is the part of a SessionEnvProvider that makes a session's
// place ready before its execution is recorded, and undoes it when that
// fails.
type sessionPreparer interface {
	PrepareSession(executionID string)
	DropSession(executionID string)
}

// CredentialChannelsOptions configures the channels.
type CredentialChannelsOptions struct {
	// ProxyURL is the base address of the proxy a host Legato serves, ""
	// when none does. Proxied credentials get no variables without it.
	ProxyURL func() string
	// SSHSocketDir holds the agent socket of each execution.
	SSHSocketDir string
	// KnownHosts names hosts by their keys for ssh logins.
	KnownHosts string
	// OnSession is called for each session that was given an SSH socket,
	// so a host process can open it before the agent starts.
	OnSession func(taskID, executionID string)
	// LegatoBin is the legato binary sessions run as git's credential
	// helper (a GitHub credential).
	LegatoBin string
	// WrapperDir holds the gh wrapper a session with a GitHub credential
	// finds first on its PATH.
	WrapperDir string
	// GHConfigDir, when set, is the empty gh configuration a session with
	// a GitHub credential gets (GH_CONFIG_DIR), so its gh never finds the
	// person's own login.
	GHConfigDir string
}

// CredentialChannels are the channels that give agents credentials without
// giving them the secret: the http-proxy channel (a placeholder key and
// Legato's proxy) and the ssh-agent channel (a socket that signs logins).
// It is the backend of both: every use goes through the broker.
type CredentialChannels struct {
	broker *CredentialBroker
	opts   CredentialChannelsOptions

	mu      sync.Mutex
	publics map[string]ssh.PublicKey // public keys only; private keys are read for each signature
	github  githubState
	// onPush are told of each push GitHub accepted.
	onPush []func(GitPush)
	// onBranch is told of each branch an agent's session pushed under
	// legato/ or opened a pull request from.
	onBranch func(AgentBranch)
	// pushReader reads what a push changes; nil leaves pushes unread.
	pushReader PushReader
}

// NewCredentialChannels builds the channels of the broker's credentials.
func NewCredentialChannels(broker *CredentialBroker, opts CredentialChannelsOptions) *CredentialChannels {
	return &CredentialChannels{broker: broker, opts: opts, publics: map[string]ssh.PublicKey{}}
}

func (c *CredentialChannels) withChannel(channel string) []brokerCredential {
	var out []brokerCredential
	for _, bc := range c.broker.all() {
		if listHas(bc.profile.Channels, channel) {
			out = append(out, bc)
		}
	}
	return out
}

// HasProxy reports whether a credential uses the http-proxy channel.
func (c *CredentialChannels) HasProxy() bool { return len(c.withChannel(ChannelHTTPProxy)) > 0 }

// HasSSH reports whether a credential uses the ssh-agent channel, or a vault
// gives them.
func (c *CredentialChannels) HasSSH() bool {
	return len(c.withChannel(ChannelSSHAgent)) > 0 || c.broker.hasSourceChannel(ChannelSSHAgent)
}

// SSHSocketName names the agent socket in its execution's folder.
const SSHSocketName = "agent.sock"

// SSHSocketPath is the agent socket of an execution, alone in a folder of
// its own (<ssh>/<execution>/agent.sock). The sandbox binds that folder, not
// the socket: a socket made again at the path (a restarted Legato serving
// it, LEG-720) is a new file, which a bind of the old one never shows.
func (c *CredentialChannels) SSHSocketPath(executionID string) string {
	return filepath.Join(c.opts.SSHSocketDir, executionID, SSHSocketName)
}

// LegacySSHSocketPath is where Legato put an execution's agent socket
// before it had a folder of its own (<ssh>/<execution>.sock). An agent
// started then still names it after an upgrade.
func (c *CredentialChannels) LegacySSHSocketPath(executionID string) string {
	return filepath.Join(c.opts.SSHSocketDir, executionID+".sock")
}

// PrepareSession makes the folder of an execution's agent socket, before the
// execution is recorded: a channel host that finds a running execution with
// no folder takes its agent for one given an older Legato's flat path, which
// the folder, made by whichever process spawns, says it is not (LEG-720).
func (c *CredentialChannels) PrepareSession(executionID string) {
	if !c.HasSSH() || c.opts.SSHSocketDir == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(c.SSHSocketPath(executionID)), 0o700); err != nil {
		log.Printf("credentials: the SSH agent socket's folder: %v", err)
	}
}

// DropSession removes what PrepareSession made for an execution that was not
// recorded, which no channel host would.
func (c *CredentialChannels) DropSession(executionID string) {
	if c.HasSSH() && c.opts.SSHSocketDir != "" {
		_ = os.Remove(filepath.Dir(c.SSHSocketPath(executionID)))
	}
}

var envName = regexp.MustCompile(`[^A-Z0-9]+`)

// credentialEnvName is a credential's name as it starts a variable name.
func credentialEnvName(name string) string {
	return strings.Trim(envName.ReplaceAllString(strings.ToUpper(name), "_"), "_")
}

// SessionEnv makes a placeholder for each proxied credential and names the
// session's SSH socket. An agent of a Legato with no such credential gets
// nothing, and keeps the SSH_AUTH_SOCK it inherits.
func (c *CredentialChannels) SessionEnv(ctx context.Context, taskID, executionID string) (map[string]string, error) {
	env := map[string]string{}
	for _, name := range c.HiddenEnv() {
		env[name] = ""
	}
	base := ""
	if c.opts.ProxyURL != nil {
		base = strings.TrimRight(c.opts.ProxyURL(), "/")
	}
	for _, bc := range c.withChannel(ChannelHTTPProxy) {
		if base == "" {
			continue
		}
		placeholder, err := newPlaceholder()
		if err != nil {
			return nil, err
		}
		if err := c.broker.db.CreateCredentialPlaceholder(ctx, hashPlaceholder(placeholder), executionID, taskID, bc.config.Name); err != nil {
			return nil, err
		}
		upper := credentialEnvName(bc.config.Name)
		for key, value := range bc.profile.Env {
			key = strings.ReplaceAll(key, "{NAME}", upper)
			value = strings.ReplaceAll(value, "{placeholder}", placeholder)
			value = strings.ReplaceAll(value, "{base_url}", base+"/c/"+bc.config.Name)
			value = strings.ReplaceAll(value, "{username}", bc.username)
			env[key] = value
		}
		if bc.profile.Git != "" {
			legato := c.opts.LegatoBin
			if legato == "" {
				legato = "legato"
			}
			githubEnv(env, legato, bc.config.Name, base, strings.TrimSuffix(bc.profile.Git, "/"))
			if c.opts.GHConfigDir != "" {
				if err := os.MkdirAll(c.opts.GHConfigDir, 0o700); err != nil {
					log.Printf("credentials: the agents' gh configuration: %v", err)
				} else {
					_ = os.Chmod(c.opts.GHConfigDir, 0o700)
					env["GH_CONFIG_DIR"] = c.opts.GHConfigDir
					// gh takes GH_TOKEN before its keyring, where the
					// person's login is; the wrapper puts a read token here.
					env["GH_TOKEN"] = GHSignedOut
				}
			}
			if c.opts.WrapperDir != "" {
				if err := writeGHWrapper(c.opts.WrapperDir, legato); err != nil {
					log.Printf("credentials: the gh wrapper: %v", err)
				} else {
					env["PATH"] = c.opts.WrapperDir + string(os.PathListSeparator) + os.Getenv("PATH")
					// Login shells rebuild PATH from the person's files.
					if shell, err := ShellStartup(c.opts.WrapperDir); err != nil {
						log.Printf("credentials: the shells' startup files: %v", err)
					} else {
						for k, v := range shell {
							env[k] = v
						}
					}
				}
			}
		}
	}
	if c.HasSSH() && c.opts.SSHSocketDir != "" {
		env["SSH_AUTH_SOCK"] = c.SSHSocketPath(executionID)
		c.PrepareSession(executionID) // a spawn has, before it recorded the execution
		if c.opts.OnSession != nil {
			c.opts.OnSession(taskID, executionID)
		}
	}
	return env, nil
}

// alwaysHidden are the variables that unlock Legato's secrets: the
// 1Password service account token and the passphrase of Legato's store.
var alwaysHidden = []string{"OP_SERVICE_ACCOUNT_TOKEN", "LEGATO_SECRETS_PASSPHRASE"}

// HiddenEnv names the variables an agent session gets set empty, whatever
// Legato or the tmux server inherited: those that unlock Legato's secrets,
// and those env:// credentials of the proxy and SSH channels are read from.
// A helper credential's variable is kept, since legato credential get reads
// it in the agent's own session.
func (c *CredentialChannels) HiddenEnv() []string {
	names := append([]string{}, alwaysHidden...)
	for _, bc := range c.broker.all() {
		if bc.ref.Scheme != "env" {
			continue
		}
		if listHas(bc.profile.Channels, ChannelHTTPProxy) || listHas(bc.profile.Channels, ChannelSSHAgent) {
			names = append(names, bc.ref.Path)
		}
	}
	return names
}

// EndSession ends an execution's placeholders.
func (c *CredentialChannels) EndSession(ctx context.Context, executionID string) error {
	return c.broker.db.RevokeCredentialPlaceholders(ctx, executionID)
}

func newPlaceholder() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "lgk_" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)), nil
}

func hashPlaceholder(placeholder string) string {
	sum := sha256.Sum256([]byte(placeholder))
	return hex.EncodeToString(sum[:])
}

// Proxy is the http-proxy channel's handler, nil with no proxied credential.
// It looks each request's credential up in the broker as it is then, so a
// credential's upstream, key place or username changed in the settings is
// served at once, and a removed one is served no more.
func (c *CredentialChannels) Proxy() *credential.HTTPProxy {
	if len(c.withChannel(ChannelHTTPProxy)) == 0 {
		return nil
	}
	return &credential.HTTPProxy{Backend: c, Lookup: c.proxyCredential}
}

// proxyCredential is a proxied credential as the proxy serves it now.
func (c *CredentialChannels) proxyCredential(name string) (credential.ProxyCredential, bool) {
	for _, bc := range c.withChannel(ChannelHTTPProxy) {
		if bc.config.Name != name || bc.upstream == nil {
			continue
		}
		upstream := *bc.upstream
		pc := credential.ProxyCredential{
			Name: bc.config.Name, Upstream: &upstream, Username: bc.username, Key: bc.key, APIPrefix: bc.profile.APIPrefix,
			Inspector: credential.RestInspector{Host: bc.upstream.Host, Routes: bc.profile.Routes},
		}
		if bc.profile.Git != "" {
			if git, err := url.Parse(bc.profile.Git); err == nil {
				pc.Git, pc.Tokens = git, true
			}
		}
		return pc, true
	}
	return credential.ProxyCredential{}, false
}

// ResolvePlaceholder says whose a placeholder is, while its session runs.
func (c *CredentialChannels) ResolvePlaceholder(ctx context.Context, placeholder string) (string, credential.Execution, bool, error) {
	if !strings.HasPrefix(placeholder, "lgk_") {
		return "", credential.Execution{}, false, nil
	}
	p, err := c.broker.db.ResolveCredentialPlaceholder(ctx, hashPlaceholder(placeholder))
	if errors.Is(err, store.ErrNotFound) {
		return "", credential.Execution{}, false, nil
	}
	if err != nil {
		return "", credential.Execution{}, false, err
	}
	return p.Credential, credential.Execution{TaskID: p.TaskID, ExecutionID: p.ExecutionID}, true, nil
}

// Authorize checks a proxied request with the broker. A use that needs the
// person waits as a request does.
func (c *CredentialChannels) Authorize(ctx context.Context, use credential.ProxyUse) (credential.Decision, error) {
	return c.authorize(ctx, CredentialUse{TaskID: use.TaskID, ExecutionID: use.ExecutionID, Credential: use.Credential,
		Operation: use.Operation, Resource: use.Resource, Amounts: use.Amounts, Call: use.Method + " " + use.Path})
}

func (c *CredentialChannels) authorize(ctx context.Context, use CredentialUse) (credential.Decision, error) {
	d, err := c.broker.Authorize(ctx, use)
	if err != nil {
		return credential.Decision{}, err
	}
	out := credential.Decision{Allowed: d.Allowed, ApprovalID: d.ApprovalID, Reason: d.Reason}
	if !d.Allowed && d.ApprovalID != "" {
		if approval, err := c.broker.approvals.Get(ctx, d.ApprovalID); err == nil && approval.Status == store.ApprovalPending {
			out.Pending = true
		}
	}
	return out, nil
}

// Measured adds what a proxied request measured after it ended.
func (c *CredentialChannels) Measured(ctx context.Context, use credential.ProxyUse, amounts map[string]int64) {
	c.broker.RecordMeasured(ctx, use.Credential, amounts)
}

// SSHServer is the ssh-agent channel's server, nil with no ssh credential.
func (c *CredentialChannels) SSHServer() *credential.SSHAgentServer {
	if !c.HasSSH() {
		return nil
	}
	return &credential.SSHAgentServer{Backend: sshBackend{c}, KnownHosts: credential.KnownHosts{Path: c.opts.KnownHosts}, Candidates: c.sshHosts}
}

// sshHosts are the host names the ssh rules name, to match hashed
// known_hosts entries.
func (c *CredentialChannels) sshHosts() []string {
	seen := map[string]bool{}
	var hosts []string
	for _, bc := range c.withChannel(ChannelSSHAgent) {
		for _, r := range bc.rules {
			_, rest, ok := strings.Cut(r.Resource, "@")
			if !ok || strings.ContainsAny(rest, "*?[{/") || rest == "" || seen[rest] {
				continue
			}
			seen[rest] = true
			hosts = append(hosts, rest)
		}
	}
	sort.Strings(hosts)
	return hosts
}

// Keys are the public keys of the ssh credentials.
// A vault's keys are listed again when the list is stale, so a key added
// to the vault is offered without a restart.
func (c *CredentialChannels) Keys(ctx context.Context) ([]credential.SSHKey, error) {
	c.broker.refreshIfStale(ctx)
	var keys []credential.SSHKey
	for _, bc := range c.withChannel(ChannelSSHAgent) {
		name := bc.config.Name
		// The secret reference is part of the key: a credential whose
		// secret changes while Legato runs offers its new key.
		cacheKey := name + "\x00" + bc.config.Secret
		if bc.item != nil {
			cacheKey = fmt.Sprintf("%s@%s/%d", name, bc.item.ID, bc.item.Version)
		}
		c.mu.Lock()
		public := c.publics[cacheKey]
		c.mu.Unlock()
		if public == nil {
			var err error
			public, err = c.publicKey(ctx, bc)
			if err != nil {
				log.Printf("credentials: %s: %v", name, err)
				continue
			}
			c.mu.Lock()
			c.publics[cacheKey] = public
			c.mu.Unlock()
		}
		keys = append(keys, credential.SSHKey{Credential: name, Public: public})
	}
	return keys, nil
}

// publicKey reads a key's public half: from its vault item's public key
// field when it has one, so listing keys reads no private key.
func (c *CredentialChannels) publicKey(ctx context.Context, bc brokerCredential) (ssh.PublicKey, error) {
	if bc.item != nil {
		if lister, ok := c.broker.stores["op"].(vaultLister); ok {
			if line, err := lister.Field(ctx, bc.item.VaultID, bc.item.ID, "public key"); err == nil {
				if public, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line)); err == nil {
					return public, nil
				}
			}
		}
	}
	signer, err := c.Signer(ctx, bc.config.Name)
	if err != nil {
		return nil, err
	}
	return signer.PublicKey(), nil
}

// Signer reads an ssh credential's private key.
func (c *CredentialChannels) Signer(ctx context.Context, name string) (ssh.Signer, error) {
	secret, err := c.broker.readSecret(ctx, name)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.ParsePrivateKey(secret.Value)
	if err != nil {
		var missing *ssh.PassphraseMissingError
		if errors.As(err, &missing) {
			return nil, fmt.Errorf("the key of %s has a passphrase; store it without one", name)
		}
		return nil, fmt.Errorf("the secret of %s is not an SSH private key", name)
	}
	return signer, nil
}

// Authorize implements the ssh-agent backend: a login waits for the person
// as a request does, up to the broker's wait.
func (c *CredentialChannels) authorizeSSH(ctx context.Context, use credential.SSHUse) (credential.Decision, error) {
	call := "sign " + use.Operation
	return c.authorize(ctx, CredentialUse{TaskID: use.TaskID, ExecutionID: use.ExecutionID, Credential: use.Credential,
		Operation: use.Operation, Resource: use.Resource, Amounts: use.Amounts, Call: call})
}

// Refused records a sign request turned down before the rules were asked.
func (c *CredentialChannels) Refused(ctx context.Context, execution credential.Execution, name, reason string) {
	c.broker.audit(ctx, execution.TaskID, execution.ExecutionID, store.CredentialAuditEntry{Event: "refuse", Credential: name, Operation: credential.OperationSSHLogin, Detail: clip(reason, 500)})
}

// sshBackend adapts the channels to the ssh-agent backend, whose Authorize
// takes an SSHUse.
type sshBackend struct{ *CredentialChannels }

func (b sshBackend) Authorize(ctx context.Context, use credential.SSHUse) (credential.Decision, error) {
	return b.authorizeSSH(ctx, use)
}
