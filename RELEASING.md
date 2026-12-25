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
| RaidPilot for Android APK (Shelf before 2.0), signed with your key | [Shelf releases](https://github.com/elremeithi/shelf/releases), tag `android-v<versionName>` | Pushing a new `versionName` (workflow **android**), once the key secrets are set |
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

## 4. Android: Shelf, signed with your key

### Once: give GitHub your release key

The APK must always be signed with the **same** key. If it isn't, phones refuse the update.
Use the keystore you already sign Shelf with. If Shelf was never installed from a release build
and you don't have a key yet, make one on your PC (keep the file and passwords safe; losing them
means uninstalling and reinstalling Shelf on every phone):

```bash
keytool -genkeypair -v -keystore shelf-release.jks -alias shelf -keyalg RSA -keysize 4096 -validity 10000
```

Add four repository secrets in **github.com/elremeithi/shelf → Settings → Secrets and variables →
Actions → New repository secret**:

| Secret | Value |
|---|---|
| `SHELF_KEYSTORE_BASE64` | the `.jks` file as base64 (below) |
| `SHELF_KEYSTORE_PASSWORD` | the keystore password |
| `SHELF_KEY_ALIAS` | the alias, e.g. `shelf` |
| `SHELF_KEY_PASSWORD` | the key password (often the same as the keystore password) |

To get the base64 on Windows, in PowerShell (it lands on the clipboard; paste it as the secret):

```powershell
[Convert]::ToBase64String([IO.File]::ReadAllBytes("C:\path\to\shelf-release.jks")) | Set-Clipboard
```

Or with the GitHub CLI:

```bash
gh secret set SHELF_KEYSTORE_BASE64 -R elremeithi/shelf --body "$(base64 -w0 shelf-release.jks)"
```

Then **Actions → android → Run workflow** publishes the current version (1.7) as
**RaidPilot for Android 1.7**.

### Each release

Raise `versionCode` (by 1) and `versionName` in `android/app/build.gradle`, then push. The
**android** workflow builds and signs the APK and publishes the release.

### Installing

On the phone, open the release page, download `shelf-android-<version>.apk` and open it. Allow
installs from the browser when Android asks. If Android says the app *conflicts with an existing
package*, the installed copy was signed with another key: uninstall Shelf once, then install.

## 5. DialDeck

DialDeck has its own process, in its repository's `CLAUDE.md`. In short: bump the version, build
with `node build.mjs` and `android/build.sh` (the APK is signed with `android/dialdeck-release.keystore`
on your machine), put the builds in `builds/`, and push. The **Release** workflow publishes them.
Mozilla signs the Firefox build when the `AMO_JWT_ISSUER` / `AMO_JWT_SECRET` secrets are set.
