# RaidPilot for Android

The app builds directly from this directory. The original Android base at commit `06131b204fe7dee1a47bab623322a4f78cddf9d3` was incorporated from the previously prepared RaidPilot build with SMS Sync. The package stays `app.shelf.sync` for in-place updates. No other repository is checked out or modified during a build.

## Pairing and multiple phones

Use the [hub pairing wizard](../README.md#raidpilot-app-for-android) over HTTPS. A QR never contains your password, an app credential or a browser cookie. A scan can reserve an invitation once. The browser that created it must approve the waiting phone, and the phone must redeem its ticket before expiry. Closing the wizard cancels an unapproved request. Android can also use a current web sign-in on this phone. Existing native sign-ins are protected from replacement. Remove an enrolled unlock key and sign out of Clipboard before changing accounts. Review any previously saved folder connections separately.

- The hub offers permitted services for this account. Installing the phone app, granting Android permissions, enabling SMS upload, choosing a location mode, enrolling an unlock key and selecting folders remain explicit steps. Separate third-party accounts and Shizuku still require their own setup.
- **Sync phone settings** is optional. The two schedules, battery rules, small alerts and clipboard notification preference sync after edits and hourly when online. The first connection takes the hub values when present. Independent edits merge. The first accepted edit wins a conflict, including incompatible threshold or time combinations. Up to 20 previous versions per account are available under **Sync phone settings → Backups**. Confirm a restore before replacing settings. Keys, credentials, grants, the active power mode, per-device hardware settings and folder paths stay on each phone.
- **Two-way folders** compare same-size files by content when both sides are new or changed. Conflicts keep a copy. A mid-download edit stops replacement. With deletion propagation enabled, bulk deletions and permanent removal of a phone copy need confirmation. Incomplete directory listings never propagate deletions. **Move** mode still removes the local file after verifying the copy on the server.
- **SMS Sync** keeps each phone’s archive. The all-phones conversation view groups identical messages and shows their sources. Timeline retains distinct positions even with matching timestamps. Places keeps a separate entry when incoming notes or other details add information. Privacy reports use an installation ID. App backups keep versions still reported by a phone. Each service retains its own recovery and restore controls.
- For a device check, scan an expired and a valid code on a spare phone. Check both approval screens and confirm camera permission can be declined. Revoke the web, phone and folder sessions separately and check each loses only its own access. Test concurrent edits and an offline reconnect with disposable files before enabling deletion propagation.

## Search

Tap the magnifying glass in the top bar or **Search everything** above Dashboard. A physical keyboard also supports **Ctrl+K** or **⌘K**. This opens the [hub search](../README.md#search) with the same results and permissions as the web version. Tap a result to open it. Long-press the menu entry to pin Search to the home screen.

Under **Clipboard sync → Recent**, search by text or sending device. This filters the synced items already on the phone, including new arrivals. Clearing the field shows all recent items.

## Power saving

On Dashboard, tap the battery icon and open **Schedule & battery**. Set a schedule, a battery threshold, or both for each mode. All rules start off. The suggested thresholds are 30% for **Saving** and 15% for **Super saving**. If both battery rules are on, set the lower threshold for Super saving.

- Schedules follow the phone’s local clock and include the start time up to the end time. For example, Monday from 22:00 to 07:00 ends Tuesday morning.
- Battery rules apply at or below the chosen percentage while unplugged. Schedules still work while charging. Super saving wins if both modes match.
- A manual selection during an active rule lasts until the automatic mode changes. **Resume automation** or saving the rules reapplies them immediately. The previous manual setting returns when no rule applies.
- The phone handles all rules locally. Android may delay alarms during idle or when exact alarms are unavailable. While the app runs it listens for battery changes. After Android stops the process, a periodic battery check can catch up when the phone is awake. Reopen the app after a force-stop.

## Background notifications

**Dismiss** opens Android’s settings for that notification channel. Silence the channel there to keep the service running. Android controls whether ongoing notifications can be swiped away, especially from Android 14 onward. Folder sync and app transfers share the Sync progress channel. Alarms, messages, sign-in requests and SMS restore reminders keep their own actions.

## Build and test

Run the Android tests from this directory with Android SDK 35 and JDK 21.

```sh
bash gradlew :app:testDebugUnitTest
```

Running `bash gradlew :app:assembleRelease` produces an unsigned APK. The [Android release workflow](../RELEASING.md#4-raidpilot-for-android) handles signing separately.

For device verification, use test texts on a spare Android phone. Grant SMS permissions, sync two phones, check the owner’s SMS Sync page, then test with one phone offline. Confirm sent texts appear on the next sync and check duplicate counts after a rescan. Export each type of backup before testing restore. Verify the temporary SMS role can be granted and returned, including cancellation. Test in airplane mode with Wi-Fi calling off. Confirm inbox and sent items in the original messaging app before reconnecting.

SMS Sync only supports RaidPilot JSON files. There is no dependency on another backup app. See the [hub guide](../README.md#sms-sync) for storage, privacy and restoration.

## Performance checks

Use a spare Android phone with USB debugging authorized. Run `bash measure-device.sh launch` only on that test phone because each cold launch stops the application and interrupts its background services. Record five cold starts and warm returns for each version. For battery and frame comparisons, run `bash measure-device.sh snapshot` before and after matching usage and screen-off intervals. Compare changes over the interval with identical radio, charging and display conditions. Test incoming SMS, OTPs, approval prompts, critical alerts, alarms and recovery after losing Wi-Fi in every power mode. Treat missed events as regressions.
