# Mobile | Cloud | All | User

Open Settings as the owner in the web app or Android WebView. The summary counts shortcuts separately from marked service switches. The mode is shared across owner clients. Android refreshes its drawer using authenticated /api/me and caches the last profile offline. Changes require a connection. No preset applies on upgrade.

| Setting or capability | Mobile | Cloud | All | User |
|---|---|---|---|---|
| Marked service switches for Notes, Office, Places, Podcasts and Phone privacy | Off | On | On | Restore eligible manual switches |
| Local Android shortcuts for QR Scanner, alarms, notifications and toasts, battery monitor, keep awake and widgets | Show | Hide | Show | Manual |
| Hybrid Android shortcuts for one-time codes and malware check | Show | Show | Show | Manual |
| Online shortcuts for ticker, folder sync, clipboard sync, phone settings sync, SMS Sync, timeline, TV playback, phone apps and privacy check | Hide | Show | Show | Manual |
| Market news, remaining available hub applications, clipboard and configured assistant | Hide | Show | Show | Manual |
| Essential account, connection, settings, search, update and security controls | Keep | Keep | Keep | Keep |
| Every unmarked runtime service switch, permission and background task | Keep | Keep | Keep | Keep |

Mobile can leave the optional web menu empty. Hybrid tools support local inspection or copying. Definition updates and cross-device delivery require connectivity. Cloud includes LAN services.

Marked switches change the stored server Off list after confirmation. Finish edits before accepting. Environment locks and services granted to other people are excluded. Notes requires enabled Flowchat with no delegated Flowchat access. Unmarked switches include storage, sync, public access, DNS, Pi-hole, assistant, workers and listeners. Only their optional shortcuts can change. Presets never grant permission, enroll devices, enable AI or start a sync.

QR launch and ticker activation also honor the cached mode and their own master switches. The news API checks menu availability. Hiding other shortcuts is a navigation preference. It does not revoke authorization, erase data, stop existing background work or block all deep links.

User is the initial mode. Selecting a preset saves manual choices. Switching between presets retains those choices. Selecting User restores them for eligible services. Editing a shortcut or successfully changing a service switch takes the current combination as the new User configuration. Reload after a stale revision conflict.
