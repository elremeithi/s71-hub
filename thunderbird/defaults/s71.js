// First-run settings for Thunderbird in this container. They are defaults: anything changed in
// Thunderbird itself is kept in the profile and wins.

// The browser page is the window: no second title bar with its own close button.
pref("mail.tabs.drawInTitlebar", false);

// No start page, "what's new" or donation tab, and no question about being the default mail app.
pref("mailnews.start_page.enabled", false);
pref("mailnews.start_page_override.mstone", "ignore");
pref("app.donation.eoy.version.viewed", 999);
pref("mail.shell.checkDefaultClient", false);
pref("datareporting.policy.dataSubmissionPolicyBypassNotification", true);

// Every moving frame has to travel to the browser: jump instead of gliding.
pref("general.smoothScroll", false);
pref("ui.prefersReducedMotion", 1);

// Images in mail stay blocked until asked for, as Thunderbird does by default.
pref("mailnews.message_display.disable_remote_image", true);

// Attachments go to the Files folder. The others in the container aren't on the server's shares.
pref("browser.download.folderList", 2);
pref("browser.download.dir", "/files");
pref("messenger.save.dir", "/files");
pref("mail.compose.attach.dir", "/files");
