# Publishing RaidPilot, Shelf and the apps

What GitHub does by itself, and the few steps that are yours. Each "once" step is needed only the
first time.

| What | Where it ends up | How it gets there |
|---|---|---|
| RaidPilot Docker image | `ghcr.io/elremeithi/s71-hub` (`latest`, the version, the commit) | Every push to `main` (workflow **build**) |
| Fastmail image | `ghcr.io/elremeithi/s71-fastmail` (`latest`, the commit) | Every push to `main`, once it was tried (workflow **build**). Make it public after the first build, see below |
| Isolated browser image | `ghcr.io/elremeithi/s71-browser` (`latest`, the commit) | Every push to `main`, once its network block and wiping were tested (workflow **build**) |
| RaidPilot release: `S71Hub.exe`, `s71-hub.xml` (Unraid template) | [Releases](https://github.com/elremeithi/s71-hub/releases), tag `v<VERSION>` | Pushing a new number in `VERSION` |
| S71 Panic plugin for Unraid | [Release `s71-panic`](https://github.com/elremeithi/s71-hub/releases/tag/s71-panic), always the same address | Pushing a new date in `panic-plugin/VERSION` to `main` (workflow **panic plugin**) |
| Shelf Docker image (standalone Shelf) | `ghcr.io/elremeithi/shelf` | Every push to Shelf's `main` (workflow **docker**) |
| RaidPilot for Android APK (Shelf before 2.0), signed with your key | [Android releases](https://github.com/elremeithi/s71-hub/releases/tag/android-latest) | Increase both Android versions and push to main after configuring signing |
| DialDeck (extension, APK, screenshot worker) | [DialDeck releases](https://github.com/elremeithi/Dialdeck/releases) | Its own **Release** workflow; see DialDeck's `CLAUDE.md` |

## 1. GitHub

### Once: let Unraid pull the images

New images on GitHub start out **private**, and Unraid can't pull a private image without signing in.
Pick one:

- **Make them public (simplest).** On GitHub: your profile → **Packages** → **s71-hub** →
  **Package settings** → **Change visibility** → **Public**. Do the same for **shelf** (and
  **dialdeck-worker** if you use it). Only the images become public; the code stays as it is.
- **Keep them private.** Make a token at GitHub → Settings → Developer settings → Personal access
  tokens → *Tokens (classic)*, with only the `read:packages` scope. Then in the Unraid terminal:

  ```bash
  docker login ghcr.io -u elremeithi
  ```

  Paste the token as the password. Unraid remembers it.

### Each release

1. Change the number in `VERSION`, for example `1.0.1`, and push to `main`.
2. Watch **Actions → build**: *test*, *image*, then *release*. That's all.

The first release, `v1.0.0`, is made by the first run of this workflow. If it didn't run, start it
yourself: **Actions → build → Run workflow**.

## 2. Unraid: the app under "Private Apps"

Community Applications lists every template in its `private` folder under **Apps → Private Apps**.
In the Unraid terminal (or over SSH):

```bash
mkdir -p /boot/config/plugins/community.applications/private/S71
```

```bash
wget -O /boot/config/plugins/community.applications/private/S71/s71-hub.xml https://raw.githubusercontent.com/elremeithi/s71-hub/main/hub/unraid-template.xml
```

For Shelf on its own (not needed with RaidPilot, which already has Shelf):

```bash
wget -O /boot/config/plugins/community.applications/private/S71/shelf.xml https://raw.githubusercontent.com/elremeithi/shelf/main/unraid/shelf.xml
```

Then **Apps → Private Apps → S71-Hub → Install**. Fill in the hub password and the other settings,
then **Apply**.

- **Without Community Applications:** copy the file to `/boot/config/plugins/dockerMan/templates-user/my-s71-hub.xml`
  instead, then **Docker → Add Container** and pick **S71-Hub** under *Template*.
- **Updating:** Unraid shows *update ready* on the Docker tab when a new `latest` image is out.
  Click it, or use **Check for Updates**.
- **Automatic updates on Unraid.** After the first manual update, sign in as the owner and enable **Settings → Docker updates → Update RaidPilot automatically**. Keep the container name `S71-Hub`, its saved template and `ghcr.io/elremeithi/s71-hub:latest`. The hub uses its existing Unraid API keys for Docker read and update access. No inbound webhook, Docker socket or NAS credentials in GitHub are needed.
- The build workflow moves `latest` only after the startup test passes. Every three minutes the hub checks the newest main build on GitHub. A successful higher build triggers Unraid to re-create only this running container. Backups, restores and panic mode defer the check. Appdata and template settings stay in place. The hub disconnects briefly. After a failed pull it waits 30 minutes and tries at most three times per build. Check **Logs → Hub** and the running build in Settings. Turn the same switch off before reverting to a previous build.
- **Pinning a version:** set *Repository* to `ghcr.io/elremeithi/s71-hub:1.0.0` instead of `:latest`.

## 3. Windows: the RaidPilot tray app

Download `S71Hub.exe` from the release, or from the hub's **Clipboard** page (**Download for
Windows**). The two are the same build. Run it and sign in with your hub user. Windows SmartScreen
may warn once because the app isn't code-signed: **More info → Run anyway**.

## 4. RaidPilot for Android

Use the original signing identity for `app.shelf.sync`. In **s71-hub → Settings → Secrets and variables → Actions**, configure these repository secrets from the original secure backup. GitHub cannot reveal an existing secret value. Never put the key, credentials or encoded keystore in a commit or logs.

| Name | Value |
|---|---|
| `RAIDPILOT_KEYSTORE_BASE64` | Original release keystore encoded as base64 |
| `RAIDPILOT_KEYSTORE_PASSWORD` | Keystore password |
| `RAIDPILOT_KEY_ALIAS` | Original signing alias, required only for keystores with multiple entries |
| `RAIDPILOT_KEY_PASSWORD` | Key password, optional if identical to the store password |

The workflow selects a single keystore entry automatically, even if the configured alias is stale. For multiple entries it requires the original alias.

**Optional certificate check.** No fingerprint setting is required. To restrict every run to a known release certificate, set the **Variables** entry `RAIDPILOT_CERT_SHA256` to the signer certificate SHA-256 reported by `apksigner verify --print-certs known-good.apk` for a trusted release. This is a public certificate fingerprint, distinct from the APK file checksum. If set, an invalid value or mismatch stops the build.

**Actions → RaidPilot Android → Run workflow** on main defaults to a verification build without publishing. Before Gradle starts, the workflow signs a temporary file and verifies its signature against the keystore certificate. The signing job requires that same certificate before signing and checks the final APK signature, app ID and version. Only the isolated preflight and signing jobs receive credentials. Neither checks out the repository. Both remove the temporary keystore.

Use **Only test the signing key** to verify the key and passwords and see the public certificate fingerprint without building or publishing. With no fingerprint configured, the workflow checks consistency within each run. It cannot detect a different keystore supplied for a later run. Keep the original signing key for Android updates.

For a release, increase both `versionName` and `versionCode` in `android/app/build.gradle` and push to main. That path triggers automatic publication. Alternatively run the manual workflow with Publish selected. The Android channel uses a mutable `android-latest` GitHub release with immutable versioned APK filenames. No published APK is overwritten. The first channel release is marked as non-latest to preserve the desktop release.

From version 3.3, open **⋮ → Check for updates** in RaidPilot on Android. The same action is at the bottom of the side menu. It checks the public `android-latest` channel directly, even with an older hub. On first use, allow installs from RaidPilot and return to the app. RaidPilot checks the APK against the installed package, version and signing certificate before Android asks you to confirm the update. If an older hub and app have no updater, open the [Android release](https://github.com/elremeithi/s71-hub/releases/tag/android-latest) and install the highest build over the current app once. Keep the existing app installed.

The updated hub checks the channel when a signed-in Android WebView opens and every ten minutes while visible. The hub offers the highest build number. The user can download it and tap Update in Android. A dismissal suppresses reminders for that build for a day. If Android reports a signature conflict, stop and check the certificate.

## 5. DialDeck

DialDeck has its own process, in its repository's `CLAUDE.md`. In short: bump the version, build
with `node build.mjs` and `android/build.sh` (the APK is signed with `android/dialdeck-release.keystore`
on your machine), put the builds in `builds/`, and push. The **Release** workflow publishes them.
Mozilla signs the Firefox build when the `AMO_JWT_ISSUER` / `AMO_JWT_SECRET` secrets are set.
