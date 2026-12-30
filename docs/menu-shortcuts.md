# Home screen and desktop shortcuts

On Android, hold a destination in the side menu, select **Add**, then confirm the launcher prompt if offered. Tap normally to open the item. The launcher controls placement and may reject requests or already have the shortcut. On an unsupported launcher, try a RaidPilot widget.

Pinning a destination stores a stable ID, label and icon. Hub pages use the currently configured hub and require its authenticated menu at launch. If the hub is unreachable, the app is stopped, or the account has lost access, sign in and check the menu again. Local phone tools check the device's current feature settings. Saved standalone servers use numeric IDs. A Wake a PC shortcut opens device selection, including when there is only one computer.

On the web, hold a sidebar destination, right-click it or use Shift+F10. Drag the offered link to the desktop if the browser supports it, or open the page and use the browser's bookmark or shortcut command. The link identifies a section and excludes the current document, search and query string. Browser support for placing icons varies.

Temporary windows, sign-out, account switching, update checks and reordering controls are excluded. Sign in through RaidPilot as usual.

## Review checks

- Run the Android MenuPinsTest suite with the project's normal Robolectric setup. Use synthetic sign-ins only.
- Run tests/menu_shortcuts_ui.py with Playwright and TEST_BROWSER set to Chromium.
- On a test launcher verify cancellation, pinning, cold and warm launch, and behavior after sign-out. Check a local destination without a connection. Use a disposable fixture hub for online destinations. Leave power, sync and pairing operations untouched.
