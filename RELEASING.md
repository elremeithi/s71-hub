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
| `RAIDPILOT_KEY_ALIAS` | Original signing alias, optional for a single entry with a pinned fingerprint |
| `RAIDPILOT_KEY_PASSWORD` | Key password, optional if identical to the store password |

Under **Variables**, set `RAIDPILOT_CERT_SHA256` to the signer certificate SHA-256 digest reported by `apksigner verify --print-certs known-good.apk` for a trusted, previously installed release. This is a public certificate fingerprint, distinct from the file checksum. For a keystore with exactly one entry, the workflow can select that entry even if the configured alias is stale. It must match the pinned fingerprint before signing. Multiple entries require the correct alias. A mismatch stops signing. Never generate a replacement key to work around a failed check.

To test the key and passwords separately, use **Actions → RaidPilot Android → Run workflow → Only test the signing key** on main. GitHub signs a temporary file and shows the public certificate SHA-256 in the preflight log. This mode can run before you set the variable and always skips the APK build and publication. Compare the result with the trusted release APK before saving the fingerprint.

**Actions → RaidPilot Android → Run workflow** on main defaults to a verification build without publishing. Before starting Gradle, the preflight job checks the certificate and signs a temporary test file. Missing settings, a mismatched certificate or an unusable key stop the Android build. Only the isolated preflight and signing jobs receive credentials. Neither checks out the repository. The signing job verifies the expected certificate before and after signing, checks the app ID and versions, and removes the temporary keystore.

For a release, increase both `versionName` and `versionCode` in `android/app/build.gradle` and push to main. That path triggers automatic publication. Alternatively run the manual workflow with Publish selected. The Android channel uses a mutable `android-latest` GitHub release with immutable versioned APK filenames. No published APK is overwritten. The first channel release is marked as non-latest to preserve the desktop release.

The updated hub checks the channel when a signed-in Android WebView opens and every ten minutes while visible. The hub offers the highest build number. The user can download it and tap Update in Android. A dismissal suppresses reminders for that build for a day. If Android reports a signature conflict, stop and check the certificate.

## 5. DialDeck

DialDeck has its own process, in its repository's `CLAUDE.md`. In short: bump the version, build
with `node build.mjs` and `android/build.sh` (the APK is signed with `android/dialdeck-release.keystore`
on your machine), put the builds in `builds/`, and push. The **Release** workflow publishes them.
Mozilla signs the Firefox build when the `AMO_JWT_ISSUER` / `AMO_JWT_SECRET` secrets are set.
