package main

// Tools, Windows & Linux: the built-in settings. Each says exactly what it changes, and has a way back where
// there is one: what was there before is noted on the PC (Save-Old, note) and put back by the
// undo script; without a note it goes back to the system's own value.
//
// Do and Undo are fixed text. What you pick or type is set as a quoted variable above it (see
// pcTweak.Params), so it can't become part of the commands.

import "strings"

const winAdvanced = `HKCU:\Software\Microsoft\Windows\CurrentVersion\Explorer\Advanced`

// regTweak: one or more numbers in the registry. set is "path|name|value|Windows' own value";
// an empty last part means that Windows has no value there.
func regTweak(set ...string) (do, undo string) {
	for _, s := range set {
		f := strings.SplitN(s, "|", 4)
		do += "Set-Reg '" + f[0] + "' '" + f[1] + "' " + f[2] + "\n"
		undo += "Undo-Reg '" + f[0] + "' '" + f[1] + "'"
		if f[3] != "" {
			undo += " " + f[3]
		}
		undo += "\n"
	}
	return do, undo
}

func winReg(t pcTweak, set ...string) pcTweak {
	t.OS = "windows"
	t.Do, t.Undo = regTweak(set...)
	return t
}

const (
	catLooks = "Look and Explorer"
	catPower = "Power"
	catSys   = "System"
	catDev   = "Development"
	catGnome = "GNOME desktop"
)

func pcBuiltIn() []pcTweak {
	contentKey := `HKCU:\Software\Microsoft\Windows\CurrentVersion\ContentDeliveryManager`
	var suggestions []string
	for _, n := range []string{"SilentInstalledAppsEnabled", "SystemPaneSuggestionsEnabled", "SoftLandingEnabled", "SubscribedContent-310093Enabled",
		"SubscribedContent-338388Enabled", "SubscribedContent-338389Enabled", "SubscribedContent-338393Enabled", "SubscribedContent-353694Enabled", "SubscribedContent-353696Enabled"} {
		suggestions = append(suggestions, contentKey+"|"+n+"|0|1")
	}
	return []pcTweak{
		// ---------- Windows ----------
		{ID: "win-restore-point", OS: "windows", Cat: catSys, Name: "Make a restore point first", Admin: true, First: true,
			What:   "Saves a System Restore point before anything else, so Windows can go back to it. Fails if System Protection is off; Windows makes at most one a day.",
			NoUndo: "it only adds a restore point",
			Do:     `powershell.exe -NoProfile -Command "Checkpoint-Computer -Description 'Before RaidPilot' -RestorePointType MODIFY_SETTINGS -ErrorAction Stop"`},
		winReg(pcTweak{ID: "win-extensions", Cat: catLooks, Name: "Show file extensions", Explorer: true,
			What: "Explorer shows .exe, .pdf and other endings (HideFileExt = 0)."}, winAdvanced+"|HideFileExt|0|1"),
		winReg(pcTweak{ID: "win-hidden-files", Cat: catLooks, Name: "Show hidden files", Explorer: true,
			What: "Explorer shows hidden files and folders, but not protected system files (Hidden = 1)."}, winAdvanced+"|Hidden|1|2"),
		winReg(pcTweak{ID: "win-this-pc", Cat: catLooks, Name: "Open Explorer at This PC", Explorer: true,
			What: "New Explorer windows start at This PC instead of Home (LaunchTo = 1)."}, winAdvanced+"|LaunchTo|1|2"),
		winReg(pcTweak{ID: "win-dark", Cat: catLooks, Name: "Dark mode", Explorer: true,
			What: "Windows and apps use dark colours (AppsUseLightTheme and SystemUsesLightTheme = 0)."},
			`HKCU:\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize|AppsUseLightTheme|0|1`,
			`HKCU:\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize|SystemUsesLightTheme|0|1`),
		winReg(pcTweak{ID: "win-taskbar-left", Cat: catLooks, Name: "Taskbar icons on the left", Explorer: true,
			What: "Windows 11: Start and the taskbar icons sit at the left instead of the middle (TaskbarAl = 0)."}, winAdvanced+"|TaskbarAl|0|1"),
		{ID: "win-classic-menu", OS: "windows", Cat: catLooks, Name: "Full right-click menu", Explorer: true,
			What: "Windows 11: right-click shows the whole menu at once, without Show more options (adds an empty InprocServer32 key for the new menu, for this user).",
			Do: `reg.exe add 'HKCU\Software\Classes\CLSID\{86ca1aa0-34aa-4e8b-a509-50c905bae2a2}\InprocServer32' /f /ve
`,
			Undo: `$key = 'HKCU:\Software\Classes\CLSID\{86ca1aa0-34aa-4e8b-a509-50c905bae2a2}'
if (Test-Path -LiteralPath $key) { Remove-Item -LiteralPath $key -Recurse }
`},
		winReg(pcTweak{ID: "win-search-web", Cat: catLooks, Name: "No web results in Start", Explorer: true,
			What: "Searching in Start only looks on this PC (DisableSearchBoxSuggestions = 1, for this user)."},
			`HKCU:\Software\Policies\Microsoft\Windows\Explorer|DisableSearchBoxSuggestions|1|`),
		winReg(pcTweak{ID: "win-suggestions", Cat: catLooks, Name: "No suggested apps and tips",
			What: "Windows stops suggesting apps, tips and content in Start, Settings and notifications, and stops adding suggested apps by itself (nine ContentDeliveryManager values = 0)."},
			suggestions...),
		{ID: "win-remove-apps", OS: "windows", Cat: catSys, Name: "Remove bundled apps", UndoAdmin: true,
			What: "Removes the apps you tick, for this user only. Undo brings back those Windows still has a copy of; the others are in the Microsoft Store.",
			Params: []pcParam{{ID: "Apps", Label: "Apps to remove", Type: "many", Options: [][]string{
				{"Microsoft.BingNews", "News"}, {"Microsoft.BingWeather", "Weather"}, {"Clipchamp.Clipchamp", "Clipchamp"}, {"Microsoft.Copilot", "Copilot"},
				{"Microsoft.549981C3F5F10", "Cortana"}, {"Microsoft.WindowsFeedbackHub", "Feedback Hub"}, {"Microsoft.GetHelp", "Get Help"}, {"Microsoft.Getstarted", "Tips"},
				{"Microsoft.WindowsMaps", "Maps"}, {"Microsoft.ZuneMusic", "Media Player / Groove"}, {"Microsoft.ZuneVideo", "Films & TV"}, {"Microsoft.MicrosoftOfficeHub", "Microsoft 365 (Office hub)"},
				{"Microsoft.MixedReality.Portal", "Mixed Reality Portal"}, {"Microsoft.OutlookForWindows", "Outlook (new)"}, {"Microsoft.People", "People"}, {"Microsoft.YourPhone", "Phone Link"},
				{"Microsoft.PowerAutomateDesktop", "Power Automate"}, {"MicrosoftCorporationII.QuickAssist", "Quick Assist"}, {"Microsoft.SkypeApp", "Skype"}, {"Microsoft.MicrosoftSolitaireCollection", "Solitaire"},
				{"MSTeams", "Teams"}, {"Microsoft.Todos", "To Do"}, {"Microsoft.GamingApp", "Xbox"}, {"Microsoft.XboxGamingOverlay", "Xbox Game Bar"}, {"MicrosoftCorporationII.MicrosoftFamily", "Family"}}}},
			Do: `if ($PSVersionTable.PSVersion.Major -gt 5) { Import-Module Appx -UseWindowsPowerShell -WarningAction SilentlyContinue }
foreach ($app in $Apps) {
  $package = Get-AppxPackage -Name $app
  if ($package) { $package | Remove-AppxPackage; Write-Host "   Removed $app." } else { Write-Host "   $app isn't installed." }
}
`,
			Undo: `if ($PSVersionTable.PSVersion.Major -gt 5) { Import-Module Appx -UseWindowsPowerShell -WarningAction SilentlyContinue }
$gone = @()
foreach ($app in $Apps) {
  if (Get-AppxPackage -Name $app) { Write-Host "   $app is there already."; continue }
  $copy = Get-AppxPackage -AllUsers -Name $app | Select-Object -First 1
  if ($copy -and $copy.InstallLocation -and (Test-Path -LiteralPath "$($copy.InstallLocation)\AppxManifest.xml")) {
    Add-AppxPackage -DisableDevelopmentMode -Register "$($copy.InstallLocation)\AppxManifest.xml"
    Write-Host "   Put back $app."
  } else { $gone += $app }
}
if ($gone) { throw "Windows has no copy left of $($gone -join ', '): install from the Microsoft Store" }
`},
		{ID: "win-power-plan", OS: "windows", Cat: catPower, Name: "Power plan",
			What: "Makes this the active power plan. Many laptops only have Balanced: then this fails and nothing changes.",
			Params: []pcParam{{ID: "Scheme", Label: "Plan", Type: "choice", Default: "8c5e7fda-e8bf-4a96-9a85-a6e23a8c635c", Options: [][]string{
				{"8c5e7fda-e8bf-4a96-9a85-a6e23a8c635c", "High performance"}, {"381b4222-f694-41f0-9685-ff5bb260df2e", "Balanced"}, {"a1841308-3541-4fab-bc81-f71556f20b4a", "Power saver"}}}},
			Do: `Save-Old 'power plan' ([regex]::Match((powercfg.exe /getactivescheme | Out-String), '[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}').Value)
powercfg.exe /setactive $Scheme
`,
			Undo: `$note = Get-Old 'power plan'
$old = if ($note -and $note.Value) { $note.Value } else { '381b4222-f694-41f0-9685-ff5bb260df2e' } # Balanced
powercfg.exe /setactive $old
Clear-Old 'power plan'
`},
		{ID: "win-sleep", OS: "windows", Cat: catPower, Name: "Sleep when plugged in",
			What: "Sets when the PC goes to sleep on its own while plugged in, for the active power plan.",
			Params: []pcParam{{ID: "Minutes", Label: "Go to sleep", Type: "choice", Default: "0", Options: [][]string{
				{"0", "Never"}, {"30", "After 30 minutes"}, {"60", "After 1 hour"}, {"120", "After 2 hours"}, {"240", "After 4 hours"}}}},
			Do: `$numbers = [regex]::Matches((powercfg.exe /query SCHEME_CURRENT SUB_SLEEP STANDBYIDLE | Out-String), '0x[0-9a-fA-F]{8}')
if ($numbers.Count -ge 2) { Save-Old 'sleep plugged in' ([Convert]::ToInt64($numbers[$numbers.Count - 2].Value, 16) / 60) } # the last two: plugged in, on battery
powercfg.exe /change standby-timeout-ac $Minutes
`,
			Undo: `$note = Get-Old 'sleep plugged in'
$old = if ($note) { [int]$note.Value } else { 30 }
powercfg.exe /change standby-timeout-ac $old
Clear-Old 'sleep plugged in'
`},
		withAdmin(winReg(pcTweak{ID: "win-fast-startup", Cat: catPower, Name: "Turn off Fast Startup",
			What: "Shut down really shuts down, which other systems on the same disk and some drivers need (HiberbootEnabled = 0)."},
			`HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Power|HiberbootEnabled|0|1`)),
		withAdmin(winReg(pcTweak{ID: "win-long-paths", Cat: catDev, Name: "Allow long paths",
			What: "Apps that ask for it can use paths longer than 260 characters (LongPathsEnabled = 1)."},
			`HKLM:\SYSTEM\CurrentControlSet\Control\FileSystem|LongPathsEnabled|1|0`)),
		{ID: "win-zone", OS: "windows", Cat: catSys, Name: "Time zone", What: "Sets the time zone of this PC.",
			Params: []pcParam{{ID: "Zone", Label: "Time zone", Type: "zone"}},
			Do: `Save-Old 'time zone' (Get-TimeZone).Id
Set-TimeZone -Id $Zone
`,
			Undo: `$note = Get-Old 'time zone'
if (-not $note) { throw 'no earlier time zone was noted on this PC' }
Set-TimeZone -Id $note.Value
Clear-Old 'time zone'
`},
		{ID: "win-git", OS: "windows", Cat: catDev, Name: "Git name and e-mail", What: "Sets what you fill in, in this user's Git settings: user.name, user.email and init.defaultBranch.",
			Params: gitParams("Name", "Email", "Branch"),
			Do: `# Git may have been installed a moment ago
$env:Path = [Environment]::GetEnvironmentVariable('Path', 'Machine') + ';' + [Environment]::GetEnvironmentVariable('Path', 'User') + ';' + $env:Path
if (-not (Get-Command git -ErrorAction SilentlyContinue)) { throw 'Git is not installed' }
foreach ($pair in @('user.name', $Name), @('user.email', $Email), @('init.defaultBranch', $Branch)) {
  if (-not $pair[1]) { continue }
  Save-Old "git $($pair[0])" ([string](git config --global --get $pair[0]))
  git config --global $pair[0] $pair[1]
}
`,
			Undo: `foreach ($key in 'user.name', 'user.email', 'init.defaultBranch') {
  $note = Get-Old "git $key"
  if (-not $note) { continue }
  if ($note.Value) { git config --global $key $note.Value } else { git config --global --unset $key }
  Clear-Old "git $key"
}
$global:LASTEXITCODE = 0
`},

		// ---------- Linux ----------
		{ID: "lin-dark", OS: "linux", Cat: catGnome, Name: "Dark mode", What: "Apps and the desktop use dark colours (org.gnome.desktop.interface color-scheme = prefer-dark).",
			Do: "gset org.gnome.desktop.interface color-scheme prefer-dark", Undo: "gback org.gnome.desktop.interface color-scheme"},
		{ID: "lin-hidden-files", OS: "linux", Cat: catGnome, Name: "Show hidden files", What: "Files and the file chooser show names that start with a dot (show-hidden = true, for GTK 3 and 4).",
			Do: `ok=''
for schema in org.gtk.gtk4.Settings.FileChooser org.gtk.Settings.FileChooser; do
  if gset "$schema" show-hidden true; then ok=1; fi
done
[ -n "$ok" ]
`,
			Undo: `for schema in org.gtk.gtk4.Settings.FileChooser org.gtk.Settings.FileChooser; do
  gback "$schema" show-hidden 2>/dev/null || true
done
`},
		{ID: "lin-buttons", OS: "linux", Cat: catGnome, Name: "Minimise and maximise buttons", What: "Windows get all three buttons, not only close (button-layout = appmenu:minimize,maximize,close).",
			Do: "gset org.gnome.desktop.wm.preferences button-layout appmenu:minimize,maximize,close", Undo: "gback org.gnome.desktop.wm.preferences button-layout"},
		{ID: "lin-battery", OS: "linux", Cat: catGnome, Name: "Battery percentage", What: "The top bar shows how full the battery is, in numbers (show-battery-percentage = true).",
			Do: "gset org.gnome.desktop.interface show-battery-percentage true", Undo: "gback org.gnome.desktop.interface show-battery-percentage"},
		{ID: "lin-sleep", OS: "linux", Cat: catPower, Name: "Never sleep when plugged in", What: "GNOME no longer suspends the PC by itself while it is plugged in (sleep-inactive-ac-type = nothing).",
			Do: "gset org.gnome.settings-daemon.plugins.power sleep-inactive-ac-type nothing", Undo: "gback org.gnome.settings-daemon.plugins.power sleep-inactive-ac-type"},
		{ID: "lin-power", OS: "linux", Cat: catPower, Name: "Power mode", What: "Sets the power mode, on PCs with power-profiles-daemon (GNOME and KDE have it). Not every PC has Performance.",
			Params: []pcParam{{ID: "mode", Label: "Mode", Type: "choice", Default: "performance", Options: [][]string{{"performance", "Performance"}, {"balanced", "Balanced"}, {"power-saver", "Power saver"}}}},
			Do: `old=$(powerprofilesctl get)
note power-mode "$old"
powerprofilesctl set "$mode"
`,
			Undo: `old=$(noted power-mode) || old=balanced
powerprofilesctl set "$old"
unnote power-mode
`},
		{ID: "lin-zone", OS: "linux", Cat: catSys, Name: "Time zone", What: "Sets the time zone of this PC (timedatectl set-timezone).",
			Params: []pcParam{{ID: "zone", Label: "Time zone", Type: "zone"}},
			Do: `old=$(timedatectl show --property=Timezone --value)
note time-zone "$old"
$SUDO timedatectl set-timezone "$zone"
`,
			Undo: `old=$(noted time-zone) || { echo "   No earlier time zone was noted on this PC."; return 1; }
$SUDO timedatectl set-timezone "$old"
unnote time-zone
`},
		{ID: "lin-clock", OS: "linux", Cat: catSys, Name: "Clock in local time (next to Windows)", What: "The PC's own clock keeps local time, as Windows expects, so the time isn't wrong after switching systems (timedatectl set-local-rtc 1).",
			Do: "$SUDO timedatectl set-local-rtc 1", Undo: "$SUDO timedatectl set-local-rtc 0"},
		{ID: "lin-git", OS: "linux", Cat: catDev, Name: "Git name and e-mail", What: "Sets what you fill in, in this user's Git settings: user.name, user.email and init.defaultBranch.",
			Params: gitParams("author", "email", "branch"),
			Do: `command -v git >/dev/null || { echo "   Git is not installed."; return 1; }
one() {
  if [ -z "$2" ]; then return 0; fi
  old=$(git config --global --get "$1") || old=''
  note "git-$1" "$old"
  git config --global "$1" "$2"
}
one user.name "$author"
one user.email "$email"
one init.defaultBranch "$branch"
`,
			Undo: `for key in user.name user.email init.defaultBranch; do
  old=$(noted "git-$key") || continue
  if [ -n "$old" ]; then git config --global "$key" "$old"; else git config --global --unset "$key" || true; fi
  unnote "git-$key"
done
`},
		{ID: "lin-watches", OS: "linux", Cat: catDev, Name: "Watch more files", What: "Editors and sync tools can watch 524,288 files (adds /etc/sysctl.d/60-s71-watches.conf).",
			Do: `echo 'fs.inotify.max_user_watches = 524288' | $SUDO tee /etc/sysctl.d/60-s71-watches.conf >/dev/null
$SUDO sysctl --quiet --load /etc/sysctl.d/60-s71-watches.conf
`,
			Undo: `$SUDO rm -f /etc/sysctl.d/60-s71-watches.conf
echo "   The old limit is back after a restart."
`},
		{ID: "lin-docker", OS: "linux", Cat: catDev, Name: "Docker without sudo", What: "Adds this user to the docker group. That is as good as full administrator rights for anything this user runs. Works after you sign in again.",
			Do: `getent group docker >/dev/null || { echo "   Docker is not installed."; return 1; }
if id -nG "$(id -un)" | tr ' ' '\n' | grep -qx docker; then echo "   Already in the group."; return 0; fi
note docker-group added
$SUDO usermod -aG docker "$(id -un)"
`,
			Undo: `noted docker-group >/dev/null || { echo "   This PC wasn't changed by RaidPilot: left as it is."; return 0; }
$SUDO gpasswd -d "$(id -un)" docker
unnote docker-group
`},
	}
}

func withAdmin(t pcTweak) pcTweak { t.Admin = true; return t }

func gitParams(name, email, branch string) []pcParam {
	return []pcParam{
		{ID: name, Label: "Name", Type: "text", Hint: "Alex Example"},
		{ID: email, Label: "E-mail", Type: "text", Hint: "alex@example.com"},
		{ID: branch, Label: "First branch of a new repository", Type: "text", Default: "main"},
	}
}
