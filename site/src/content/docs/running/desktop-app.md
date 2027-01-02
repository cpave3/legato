---
title: The desktop app
description: Every Legato server in one window, each paired by four words, with approvals signed by a touch of a security key, an immurok or, on a Mac, Touch ID.
sidebar:
  order: 35
---

The Legato desktop app keeps all your Legato servers in one window. A dock down the left shows each server as a tile in its tint; click one and its web UI fills the rest of the window. Each server's page stays open, so switching is instant, and a server that goes down leaves the others alone. The app also signs approvals with a touch of a security key, such as a YubiKey, or on a Mac with Touch ID, and gathers the approvals that wait for one from every server.

:::caution
The desktop app is new. The AppImage for Linux is the main build. The Mac build is an early version (see [On a Mac](#on-a-mac)), and there is no Windows build yet.
:::

## Install it

Download `legato-desktop-x86_64.AppImage` from the [latest release that has one](https://github.com/cpave3/legato/releases), make it executable, and run it:

```bash
chmod +x legato-desktop-x86_64.AppImage
./legato-desktop-x86_64.AppImage
```

The AppImage needs a Linux with glibc 2.39 or later, such as Ubuntu 24.04, Fedora 40 or Debian 13. Not every Legato release carries a desktop build: one is made only when the app has changed.

## Pair a server

The app pairs with a server by four words, the same way the Legato app for Android does, so you never copy a token.

1. On the server, run `legato pair`, or open Settings › **Pair a device** in its web UI. It shows four words.
2. In the app, click **+** in the dock. Servers announcing themselves on the network are listed under **On this network**; click one, or type the address.
3. Type the four words and click **Pair**.

The words are never sent. The app and the server each prove they know them, and the server then sends its token and its certificate, sealed so only the app can read them. From then on the app trusts that certificate for that server and nothing else, so a server with Legato's own certificate works without installing anything, and something else on the network cannot answer in its place. The token is kept in your desktop's keyring, not in a file.

A phrase lasts five minutes and five tries. Servers are found on the network as described in [Your phone and other devices](/legato/running/devices/#found-on-the-network); some networks block that, and then you type the address.

## Choose an app theme

Open **Servers & keys** from the key icon at the foot of the dock. Under **Appearance**, choose **App theme**: **Legato**, **Dracula**, **Ocular Light**, **Ocular Dark**, **Ocular Light Vivid** or **Ocular Dark Vivid**.

A named choice applies to the desktop shell and every open server page, including pages behind other tiles. **Follow server** instead uses the active server’s preferred theme for the shell and widget; each retained page uses its own server’s preference. It keeps your local choice as fallback for no preference, an older server or an unsupported theme. Offline, it keeps that server’s last known preference; switching to another offline server uses only its own cache or your local fallback. Selecting a named theme stops following. Existing installs keep their local choice. You can also choose **App theme** in a server page’s web Settings; a compatible page asks the desktop app to save the same choice. The shell updates even when Servers & keys is closed. It is kept when you close and reopen the app. **Legato** restores the original appearance. The app does not follow your system's light/dark setting. The floating Legato widget uses the same theme for its voice capsule, conversation card and approvals feed. Its native menu keeps the operating system’s appearance.

Ocular themes retain Legato's purple action and identity colours with green activity/success in signing and voice. Links remain blue, and the original and Vivid themes keep their different accent strengths.

## Sign approvals with a security key

A [signed approval](/legato/security/credential-broker/#signed-approvals) needs a signature from a device you enrolled. In the app that device is a security key: you touch it to sign, and no agent can do that for you.

1. Click the key icon at the foot of the dock to open **Servers & keys**.
2. Under **Security keys**, click **Add a key**, give it a name, and touch the key when it blinks. Leave only that key plugged in. Some keys ask for their PIN once here, to make the key's credential; signing later is a touch alone.

The app enrolls each key on every server it has paired with, and on each server you pair later. A server that already has an enrolled device asks for the new key to be approved with a signature from one it knows, as it does for any new device.

When an approval waits for a signature, the title bar shows **to sign**. Click it: a sheet shows what you are about to sign, drawn from the exact request the key signs. Choose an option and touch the key. If no key the server knows is plugged in, the sheet waits for one and carries on when you plug it in. Each decision records whether it was signed by a touch alone or with a PIN or fingerprint. A Legato older than touch-only signing refuses a touch alone; the app says so, and updating the server fixes it.

A server's own page hands such an approval to the app too: in its approvals tray, **◈ Approve and sign** opens the same sheet (an older server says **Approve on this phone**). The page only names the approval; the app fetches what it shows and signs itself, so the page cannot change it.

### Every server's approvals

The button above the key icon, at the foot of the dock, counts the approvals waiting on every server, and each server's tile counts its own. Click it for the list. An approval that needs a signature opens the sheet; any other opens its server's page on it, where you answer it as in the web UI: a question, a plan, or a deny with a note for the agent.

To revoke a key, click **Revoke** beside it. Every server is asked to remove it; each removal is itself a signed approval, which you sign with another key (or that one, while you still have it).

### Touch ID on a Mac

On a Mac with Touch ID, **Servers & keys** also offers **Add Touch ID**. The Mac makes a key in its Secure Enclave, the chip that holds Touch ID, and the app enrolls it on every server as it does a security key. Nothing is asked when it is added. The key never leaves that chip, and it signs only after your fingerprint, so an agent cannot sign with it.

When a server knows Touch ID, the sheet asks for your fingerprint instead of a touch of your key, and the Mac's own dialog names the approval and the server. A decision signed this way is recorded as verified.

- If you add or remove a fingerprint in System Settings, the Mac retires the key: remove Touch ID in the app and add it again. Keep a security key enrolled as well, to sign that change and as a spare.
- With the lid closed and a keyboard without Touch ID, sign with a security key.

### An immurok

An [immurok](https://immurok.com) is a Bluetooth fingerprint key for Linux and macOS. It is not a passkey or a security key, so the app asks immurok's own software to sign, through the SSH agent it runs on your computer.

1. Install immurok's software, link the device and enroll your finger, as immurok's own guide says.
2. Make a key on the device just for Legato: `immurok-cli key generate-ssh legato`. Do not import a key you have used elsewhere, since a copy of it could sign without the device.
3. In **Servers & keys**, click **Add an immurok**, choose the key and click **Add**. Touch the immurok when it blinks.

From then on it works as a security key does. The app enrolls it on every server, and the sheet asks for a touch of your immurok. When a security key is plugged in too, the sheet uses the immurok, and **Use** beside the other key's name switches to it. If the immurok is out of reach, the signature fails after a few seconds; open the approval again to retry.

What a touch of it means:

- A decision is recorded as signed with a touch, never as verified. The immurok checks your fingerprint, but its signature does not say so. An approval that needs a verification, such as a command run as root, still wants your phone, a passkey with a PIN or fingerprint, or Touch ID.
- For 10 seconds after a touch the immurok signs again without one, and each signature starts the 10 seconds again. A touch for `sudo` counts too. Legato's [patch for immurok's Linux software](https://github.com/cpave3/legato/tree/main/contrib/immurok) makes every signature need a touch of its own.
- An agent in the [sandbox](/legato/security/sandbox/) cannot reach the immurok. An agent running outside it runs as you: it can ask the immurok to sign, and the device does not show what it signs. If you run agents that way and do not trust them, sign with your phone.

## The window

- The title bar is the app's own: drag it to move the window, double-click it to maximize. It names the server in front and has a button to reload its page.
- Closing the window quits the app, and the Legato widget and the tray icon go with it. The app does not keep running in the background. Starting the app while it runs brings its window to the front.
- When the server in front has a [tint](/legato/using/web-ui/), the title bar, the dock and the window's edges take its colour.
- To reorder the servers, press and hold a tile and drag it up or down; the order is kept until you change it again.
- The dock's dot on each tile is green while the server answers and red while it does not.
- The app keeps no offline copy of a server's web UI. While a server is down, the app shows its own offline screen for it, with the address and the reason it could not be reached. It keeps checking every few seconds (**Try again** checks at once), and the server's page comes back by itself when the server answers.
- Images work in agent chats as in a browser: paste a screenshot (from Spectacle, say), drop an image file on the message box, or press **Attach image**.
- Dictation, and **Talk** in a knowledge room, work in every server's page, over HTTP too: the app records for the page with `parecord` (or `arecord` when there is no `parecord`), and the server transcribes it as usual. Linux only for now. When neither is installed, the page says so: install `pulseaudio-utils` (or `alsa-utils`) and restart the app.

### The Legato widget

A small capsule at the edge of the screen shows the Reeve, whether your main can listen, and the key. Under it, a feed shows what needs you, such as approvals, while the app is not in front. It stays above your other windows and never takes the keyboard from the app you are in.

- Click the capsule to talk, as with the key.
- While you talk, it grows into a card: your words, the pause bar, what the Reeve is doing, and what it says. Its buttons are **Send now**, **Cancel**, **Stop** and **Reply**. **Stop** stops the Reeve and keeps the card, so you can talk again or close it.
- When the Reeve speaks without being asked, for example to say an agent finished, the widget shows it speaking, with its words, while the line plays on your main's speakers, then goes back to what it showed. It does not break a conversation you are having: while you talk or the Reeve answers you, the conversation stays on the card. A hidden widget stays hidden.
- If the main cannot listen, the capsule turns amber and says why. **Open settings** opens that setting on the main.
- A long message does not grow the card off the screen: it shows your latest words, after an ellipsis. The whole message still goes to the Reeve.
- Drag the capsule to put it anywhere. It stays where you drop it, also after a restart: it keeps to the nearest corner, or to the middle of the nearest edge, as far from that edge as you dropped it. A click without a drag still talks.
- To close the widget, hover over the capsule and click the small **×** at its corner. This hides only the widget: the app, the key and approvals keep working, and the widget comes back for a conversation or an approval. Turn it on again with a click on Legato's icon in the tray, or in **Servers & keys** (**Show the Legato widget**).
- Right-click the capsule to hide it, put it in a corner or the middle of an edge (**Place**), choose the screen it is on (**Screen**, with more than one screen), or open the app's settings. **Servers & keys** has the same choices.
- With several screens, the app names each by its maker and model, as the desktop's display settings do, and adds the connector (such as DP-1) when two are the same model. It remembers the screen you chose. While that screen is not connected, the widget is on your primary screen (on Wayland, the first), and it goes back when the screen returns. The corner and where you dropped it apply on the chosen screen. Hidden, it still shows while you talk, and for a few seconds after to say how the conversation ended. It also shows while the feed has something. **Servers & keys** › **Show the Legato widget** brings it back.

On KDE Plasma and other Wayland desktops (when the app runs on Wayland, not through XWayland), the AppImage brings its own `gtk-layer-shell`, so the widget stays where you put it and above other windows with nothing to install. On a desktop without layer shell (GNOME), the widget is an ordinary small window: your desktop decides where it goes, and a drag moves it only until the app restarts. On a Mac it is an ordinary window for now.

### The tray icon

While the app runs, Legato's icon is in the system tray, by the clock (the menu bar on a Mac).

- Click it to show the Legato widget, and again to hide it. This is the **Show the Legato widget** setting in **Servers & keys**, so the two always agree. A click only shows the widget: click the capsule, or press the key, to talk.
- While approvals wait or you talk to the Reeve, a hidden widget shows anyway. A click then turns the setting on with no change on screen, and the next click turns it off.
- Right-click it for a menu: **Show widget** or **Hide widget**, **Talk to the Reeve**, **Open Legato** (the window, in front), **Servers & keys…** and **Quit**.
- GNOME has no tray of its own: install and turn on the AppIndicator extension (`gnome-shell-extension-appindicator`), then start the app again. Without a tray the app runs as before, without the icon.

### Approvals in the widget's feed

When an approval waits on any of your servers, the Legato widget shows it in its feed, under the capsule, within a second or two. It does this even while you are not talking to the Reeve and even if you hid the widget, and stays shown while approvals wait. The newest is at the top. When the feed is longer than the room left on the screen, it scrolls; the capsule or the card above it stays whole.

- Each approval is one line: who asks and what, such as **Reeve: Run a command on the host**. With more than one server, the line names the server.
- Click a line to see what the approvals tray shows: the command and where it runs, each change of a Reeve change set (a host command run as root is marked), a credential's operations and resources, and the reason.
- Choose one of its options, such as **for 30 minutes** or **once** for a credential, or **Deny**. The first decision counts, wherever it is made.
- An approval that needs a signature shows **◈** on its options. Click one and touch your security key (or use Touch ID on a Mac); plug the key in first if the widget asks. **Open the sheet** opens the main window's approval sheet on it instead.
- The widget never takes the keyboard, so what needs typing opens the main window on the approval: **Deny with a note…**, an agent's question (**Answer in Legato**), a secret the Reeve asks for, and a plan.

Below the approvals, the feed lists what agents [posted for you](/legato/using/attention/#operator-items) on each server, as that server's [Attention rail](/legato/using/attention/#the-rail) shows them: one line each, such as **Action: Type /to-tickets in LEG-363's session**, naming the server when there are several. Click a line to read what it blocks. **Open** opens the main window on the agent, and **Done** marks it done and tells the agent. A question opens the main window with **Answer in Legato**, where you type your answer.

## Talk to the Reeve

The app has a key that starts talking to the [Reeve](/legato/using/reeve/) from any app: **Ctrl+Alt+Space** (on a Mac **Ctrl+Shift+Space**), and **Ctrl+Alt+Shift+Space** to stop talking.

- Open **Servers & keys** › **Talking to the Reeve** to see the keys. Click a key and press a new one to change it. A key needs Ctrl, Alt or Super with it, so it is not taken from every app. **Use the default keys** puts them back.
- Press the key to start, and again to send. Select **Hold the key to talk** to talk only while you hold it.
- On KDE Plasma with Wayland the key reaches the app through XWayland. That works when **System Settings** › **Application Permissions** › **Legacy X11 App Support** passes keys typed with Ctrl, Alt or Meta held, as it does by default. Instead, you can choose **The desktop binds it** under **How the app gets the key**: the desktop then asks which key to use, and keeps it. The change applies when the app restarts.
- When you start the app from a terminal, lines that start with `[voice key]` say which way it got the key, which keys it took, and each press and release.
- On a desktop where the key does not work, make a shortcut in the desktop's own settings that runs `xdg-open legato-desktop://voice` or `legato-desktop --voice`. It does what the key does. `legato-desktop://voice?action=cancel` or `legato-desktop --voice=cancel` stops talking.

The app talks to the Reeve of your main server. When you have several servers and none of them is the only main, choose one under **The Reeve to talk to** in **Servers & keys**. The app remembers the server, also when its address changes.

When you press the key, the app first asks the main whether it can listen. If it cannot, the app says why in one line and records nothing: for example, the Reeve's voice is off on the main, or this computer has no `parecord` or `arecord`. Otherwise it streams your voice to the main, which ends your turn when you pause. The app plays the Reeve's answer with `pw-play` (or `paplay`). It does not send your voice while it plays, so the Reeve does not hear itself. After the Reeve has spoken, you can just talk again to reply. If you say nothing, the conversation ends.

- Press the key while the Reeve speaks to stop it and reply.
- Press the key while you speak to send at once, without waiting for the pause.

Linux only for now.

## Add a worker from another server

When one of your servers should hand tasks to another ([handoff](/legato/using/handoff/)), open the main's Settings › Connections › Workers › **Add a worker** in the app. **From this app** lists your other servers. Choose the worker, and the app asks in a dialog of its own, outside the page: "Make vm-1 a worker of workstation?" On **Make it a worker**, it opens the worker's pairing request with the token it holds for that server, and the main pairs with it. You type no address or words, and the main's page never sees the worker's token. See [Main and worker instances](/legato/running/instances/#pair-a-main-instance-with-a-worker).

## Import tickets from the browser

The [browser extension](/legato/integrations/browser-extension/#import-into-the-desktop-app) can hand the tickets you import from Jira or Burnlite to the app. Select **Open ticket imports in the Legato desktop app** in the extension's options. When you click **Import to Legato** in its sidebar, the app comes to the front and asks which server to import it into. It then shows that server's board with the new card picked out.

Select **Don't ask again** to always import into the server in front. To be asked again, open **Servers & keys** and select **Ask which server to import a ticket into**.

The app tells your system that it opens `legato-desktop://` links each time it starts. An AppImage can move, so open the app once after you move it.

## Links open in your browser

A server's page stays on its server. A link to any other site (a Jira ticket, a pull request, a Burnlite task), a link that opens a new window, and a `mailto:` or `tel:` link go to your system's default browser or mail app. So does the sign-in page when you [connect an MCP server](/legato/agent-tools/mcp-tools/) that needs one. A design's frames, which come from the server's design port, show in the page.

On Linux the app hands the link to `xdg-open`, without the AppImage's own libraries and settings, and waits a few seconds for it. When `xdg-open` cannot open it, the app asks the desktop portal instead. On a Mac it uses `open`, and on Windows the system's handler for the address.

If a link does nothing:

1. Read the app's log. Started from your desktop's launcher, it is in the journal: `journalctl --user -b | grep '\[links\]'`. Started from a terminal, it is printed there. Each link gives one line: `opened with xdg-open`, `opened by the desktop portal`, or `not opened:` and the reason from both.
2. Check that your system has a default browser: `xdg-settings get default-web-browser` and `xdg-mime query default x-scheme-handler/https` should name it.
3. Check that `xdg-open https://example.com` opens it from a terminal.
4. Check that the desktop portal runs: `systemctl --user status xdg-desktop-portal`.

AppImages up to v0.25.0 gave `xdg-open` the AppImage's libraries, and on a system newer than the one the AppImage was built on, the program it starts could not load. On KDE the journal then shows lines such as `kde-open: /tmp/.mount_…/usr/lib/libcrypto.so.3: version 'OPENSSL_3.3.0' not found`. Update the app.

## Videos

The app plays the videos agents show in the side panel, and the audio of dictation, with the GStreamer plugins inside the AppImage.

AppImages up to v0.27.0 had none, and froze for good as soon as a video opened in the side panel: the window stopped answering and had to be killed. Update the app. Until you do, a Legato server with a newer web UI does not open a player in such an app: it says it cannot play the video and offers **Download the video**.

## Updates

The app keeps itself current. It checks GitHub for a newer release with a desktop build when it starts and every six hours, and when you click **Check for updates** under **This app** in **Servers & keys**. When there is one, the title bar shows **Update to vX.Y.Z**: click it, and the app downloads the new version, checks it against the release's checksums, and puts it in place of the old one, which it keeps beside it (the AppImage as `.prev`; on a Mac, a hidden `.Legato.app.prev`). Then click **Restart to update**.

A copy built from source says it is `dev` and never updates itself.

## On a Mac

There is a disk image for Apple Silicon Macs, `legato-desktop-macos-arm64.dmg`. Drag Legato to Applications. It is not notarized, so the first time macOS refuses to open it: open System Settings › Privacy & Security and click **Open Anyway** (on macOS 14 and earlier, right-click the app and choose **Open**). For now it has limits the Linux build does not:

- A server's page loads only when the Mac trusts the server's certificate: a certificate from a public authority, or Legato's own CA. When it does not, the app says so in place of the blank page and offers the CA it pinned when it paired. **Trust it on this Mac** asks for your password and trusts that CA for that server's address only. **Save the certificate** puts it in Downloads, with the steps to trust it in Keychain Access yourself, which trusts it for every site. Pairing, keys and approvals work either way.
- It updates itself only from the Applications folder. Opened from the disk image or from Downloads, macOS runs it from a read-only copy, and the app says to move it.
- The first update may be stopped by macOS: if it says Legato was prevented from modifying apps, allow Legato in System Settings › Privacy & Security › App Management, and update again.
- Touch ID is new and has had little use on a Mac.
- The app does not record for the page: dictation and **Talk** in a knowledge room have a microphone only over HTTPS. When macOS refuses it, allow Legato in System Settings › Privacy & Security › Microphone.

## Build it yourself

See [Building Legato](/legato/contributing/build/) and the app's README on GitHub: [desktop/README.md](https://github.com/cpave3/legato/blob/main/desktop/README.md). The internals are in [docs/ai/desktop.md](https://github.com/cpave3/legato/blob/main/docs/ai/desktop.md).
