# RaidPilot for Android

The app builds directly from this directory. The original Android base at commit `06131b204fe7dee1a47bab623322a4f78cddf9d3` was incorporated from the previously prepared RaidPilot build with SMS Sync. The package stays `app.shelf.sync` for in-place updates. No other repository is checked out or modified during a build.

## Search

Tap the magnifying glass in the top bar or **Search everything** above Dashboard. A physical keyboard also supports **Ctrl+K** or **⌘K**. This opens the [hub search](../README.md#search) with the same results and permissions as the web version. Tap a result to open it. Long-press the menu entry to pin Search to the home screen.

Under **Clipboard sync → Recent**, search by text or sending device. This filters the synced items already on the phone, including new arrivals. Clearing the field shows all recent items.

## Build and test

Run the Android tests from this directory with Android SDK 35 and JDK 21.

```sh
bash gradlew :app:testDebugUnitTest
```

Running `bash gradlew :app:assembleRelease` produces an unsigned APK. The [Android release workflow](../RELEASING.md#4-raidpilot-for-android) handles signing separately.

For device verification, use test texts on a spare Android phone. Grant SMS permissions, sync two phones, check the owner’s SMS Sync page, then test with one phone offline. Confirm sent texts appear on the next sync and check duplicate counts after a rescan. Export each type of backup before testing restore. Verify the temporary SMS role can be granted and returned, including cancellation. Test in airplane mode with Wi-Fi calling off. Confirm inbox and sent items in the original messaging app before reconnecting.

SMS Sync only supports RaidPilot JSON files. There is no dependency on another backup app. See the [hub guide](../README.md#sms-sync) for storage, privacy and restoration.
