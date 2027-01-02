# immurok: a touch for every signature

`touch-per-signature.patch` changes [immurok's Linux software](https://github.com/immurok/app-linux-rs) (Apache-2.0), at commit `893bff55` (v0.9.7-beta), so that each SSH signature needs a touch of its own. Legato works without it. How to sign approvals with an immurok is on the [desktop app's page](../../site/src/content/docs/running/desktop-app.md).

## Why

For 10 seconds after a touch the firmware signs again with no touch, and each signature starts the 10 seconds again. The window is the whole device's: a touch for `sudo` opens it for every SSH key, and any program running as you can use it. No setting turns it off.

Before each signature the patched daemon:

- sends `AUTH_REVOKE`, which closes the window, where the firmware has it (1.9.7, a beta as of 2026-12-28);
- otherwise waits until 11 seconds after the last command that could have opened the window. A second signature soon after a touch then starts late: touch the immurok when it blinks.

It does not stop a program running as you from writing to the immurok over Bluetooth itself, which BlueZ's default D-Bus policy allows, nor from having its own request waiting when you touch. An agent in Legato's sandbox can do neither: it has no immurok socket and no system bus.

## Installing it

Install immurok's package and set the device up first. Then build the patched daemon and have the service run it. The package's own files stay as they are, so this works on Fedora Atomic systems such as Bazzite too.

```bash
git clone https://github.com/immurok/app-linux-rs && cd app-linux-rs
git checkout 893bff55a933e475f80344cfef017f8d3ba94e89
git apply /path/to/legato/contrib/immurok/touch-per-signature.patch
cargo test -p immurok-daemon --bin immurok-daemon
cargo build --release -p immurok-daemon

sudo install -m 0755 target/release/immurok-daemon /usr/local/bin/immurok-daemon-touch
sudo restorecon -v /usr/local/bin/immurok-daemon-touch   # with SELinux
sudo mkdir -p /etc/systemd/system/immurok-daemon.service.d
sudo tee /etc/systemd/system/immurok-daemon.service.d/touch.conf <<'UNIT'
[Service]
Environment=IMMUROK_HELPER_DIR=/usr/bin
ExecStart=
ExecStart=/usr/local/bin/immurok-daemon-touch $IMMUROK_DAEMON_ARGS
UNIT
sudo systemctl daemon-reload && sudo systemctl restart immurok-daemon
```

To go back, remove `touch.conf`, then run the last line again. An update of immurok's package does not update the patched daemon: build it again, or go back.

## Trying it

```bash
export SSH_AUTH_SOCK=/run/immurok/agent.sock
ssh-add -L | grep legato > /tmp/legato.pub
for i in 1 2; do echo "$i" | ssh-keygen -Y sign -f /tmp/legato.pub -n test > /dev/null && echo "signed $i"; done
```

Each `signed` must take a touch of its own. With the package's own daemon the second appears without one.

The patch's own tests cover the cooldown's timing and how the firmware's answers are read. It has not been run against a device yet.
