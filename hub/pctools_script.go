package main

// Tools, Windows & Linux: the scripts it makes. What you ticked becomes one PowerShell or shell script that
// says at the top, and again before it starts, what it will do; asks first; skips what is
// already there; carries on after a failure and ends with a list of what failed.
//
// A name, an id or a setting typed on the page must never turn into a command in the script:
//   - every id is checked against the characters its package manager allows (checkPCApp);
//   - everything typed is written as a quoted literal (psQuote, shQuote), and names in comments
//     lose anything that could end the line (cleanLine);
//   - your own scripts are commands, so they go in whole, but as text that is only run on its
//     turn (after you said yes), and one with a mistake in it fails alone.

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// ---------- quoting ----------

// psQuote writes s as a PowerShell string. PowerShell also ends a '…' string at the curly quotes
// ‘ ’ ‚ ‛, and Windows PowerShell can misread a file's accents as those, so everything that isn't
// plain ASCII is written as its number.
func psQuote(s string) string {
	var b strings.Builder
	plain := true
	b.WriteByte('\'')
	for _, c := range s {
		switch {
		case c == '\'':
			b.WriteString("''")
		case c >= ' ' && c < 0x7f:
			b.WriteRune(c)
		case c > 0xffff:
			plain = false
			fmt.Fprintf(&b, "' + [char]::ConvertFromUtf32(0x%X) + '", c)
		default:
			plain = false
			fmt.Fprintf(&b, "' + [char]0x%04X + '", c)
		}
	}
	b.WriteByte('\'')
	if plain {
		return b.String()
	}
	return "(" + b.String() + ")"
}

// shQuote writes s as one word for sh: nothing inside '…' means anything to it but the ' itself.
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

var reShPlain = regexp.MustCompile(`^[A-Za-z0-9@._+-]+$`)

// shWord leaves a plain package name as it is, so the short command stays readable.
func shWord(s string) string {
	if reShPlain.MatchString(s) {
		return s
	}
	return shQuote(s)
}

// hidden: characters you can't see, or that make text look different from what runs (new lines,
// "write this backwards" marks, zero-width letters).
func hidden(c rune) bool {
	return unicode.IsControl(c) || unicode.In(c, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Co) || c == unicode.ReplacementChar
}

// cleanLine is for names in comments: one line, whatever is in it.
func cleanLine(s string) string {
	return strings.Map(func(c rune) rune {
		if hidden(c) {
			return -1
		}
		return c
	}, s)
}

// checkLine: a name or a setting is one line of visible text.
func checkLine(what, s string, max int) error {
	if len(s) > max {
		return fmt.Errorf("%s is too long: %d characters at most", what, max)
	}
	if strings.ContainsFunc(s, hidden) {
		return fmt.Errorf("%s has a line break or an invisible character in it", what)
	}
	return nil
}

var rePSEnd = regexp.MustCompile(`(?m)^['‘’‚‛]@`)

const pcScriptMax = 64 << 10

// checkBody: a script of your own, or a command in the checklist. It may be any command, but it
// must read as what it does.
func checkBody(what, os, s string) (string, error) {
	s = strings.TrimRight(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), "\n \t")
	if len(s) > pcScriptMax {
		return "", fmt.Errorf("%s is too long: 64 KB at most", what)
	}
	if strings.ContainsFunc(s, func(c rune) bool { return c != '\n' && c != '\t' && hidden(c) }) {
		return "", fmt.Errorf("%s has an invisible character in it, which can make text look different from what runs: type that part again", what)
	}
	if os == "windows" && rePSEnd.MatchString(s) {
		return "", fmt.Errorf("%s has a line that starts with '@ : put the here-string in \"@ … \"@ instead", what)
	}
	return s, nil
}

// ---------- the apps ----------

type pcApp struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Cat     string `json:"cat"`
	Winget  string `json:"winget,omitempty"`
	Scope   string `json:"scope,omitempty"` // winget: "user", "machine" or whatever the app prefers
	Args    string `json:"args,omitempty"`  // winget: added to the installer's own command line
	Apt     string `json:"apt,omitempty"`   // package names, with spaces between them
	Ubuntu  string `json:"ubuntu,omitempty"`
	Dnf     string `json:"dnf,omitempty"`
	Pacman  string `json:"pacman,omitempty"`
	Flatpak string `json:"flatpak,omitempty"`
	URL     string `json:"url,omitempty"`
	Note    string `json:"note,omitempty"`
}

var pcDistros = []string{"debian", "ubuntu", "fedora", "arch", "flatpak"}

var (
	reWinget  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_+-]*(\.[A-Za-z0-9_+-]+){1,7}$`)
	reApt     = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]+$`)
	reDnf     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._-]*$`)
	rePacman  = regexp.MustCompile(`^[a-z0-9@_+][a-z0-9@._+-]*$`)
	reFlatpak = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z0-9_-]+){2,}$`)
	reArgs    = regexp.MustCompile(`^[ !#-~]*$`) // plain characters without the double quote
)

func checkPackages(kind, s string, re *regexp.Regexp) (string, error) {
	f := strings.Fields(s)
	if len(f) > 20 {
		return "", fmt.Errorf("%s: 20 packages at most for one app", kind)
	}
	for _, p := range f {
		if len(p) > 128 || !re.MatchString(p) {
			return "", fmt.Errorf("%s: “%s” isn't a package name", kind, cutText(cleanLine(p), 60))
		}
	}
	return strings.Join(f, " "), nil
}

// checkPCApp tidies an app of the list and says what's wrong with it.
func checkPCApp(a *pcApp) error {
	a.Name, a.Cat, a.Note, a.URL, a.Args = strings.TrimSpace(a.Name), strings.TrimSpace(a.Cat), strings.TrimSpace(a.Note), strings.TrimSpace(a.URL), strings.TrimSpace(a.Args)
	a.Winget, a.Flatpak = strings.TrimSpace(a.Winget), strings.TrimSpace(a.Flatpak)
	if a.Name == "" {
		return errors.New("give the app a name")
	}
	if a.Cat == "" {
		a.Cat = "My apps"
	}
	if err := errors.Join(checkLine("the name", a.Name, 80), checkLine("the group", a.Cat, 40), checkLine("the note", a.Note, 300)); err != nil {
		return err
	}
	if a.URL != "" {
		u, err := checkTarget(a.URL)
		if err != nil {
			return fmt.Errorf("the link: %w", err)
		}
		a.URL = u
	}
	if a.Winget != "" && (len(a.Winget) > 200 || !reWinget.MatchString(a.Winget)) {
		return errors.New("winget: enter the exact id, such as Mozilla.Firefox (winget search shows it)")
	}
	if a.Flatpak != "" && (len(a.Flatpak) > 200 || !reFlatpak.MatchString(a.Flatpak)) {
		return errors.New("Flatpak: enter the app's id on Flathub, such as org.mozilla.firefox")
	}
	if !slices.Contains([]string{"", "user", "machine"}, a.Scope) {
		return errors.New("winget: install for you, for everyone, or as the app prefers")
	}
	// Windows PowerShell passes a " inside an argument on wrongly, and a \ at the end would hide
	// the closing one it adds itself.
	if len(a.Args) > 300 || !reArgs.MatchString(a.Args) || strings.HasSuffix(a.Args, `\`) {
		return errors.New(`winget: installer options can't have " in them or end with \`)
	}
	var err error
	if a.Apt, err = checkPackages("apt", a.Apt, reApt); err != nil {
		return err
	}
	if a.Ubuntu != "-" {
		if a.Ubuntu, err = checkPackages("apt on Ubuntu", a.Ubuntu, reApt); err != nil {
			return err
		}
	}
	if a.Dnf, err = checkPackages("dnf", a.Dnf, reDnf); err != nil {
		return err
	}
	if a.Pacman, err = checkPackages("pacman", a.Pacman, rePacman); err != nil {
		return err
	}
	if a.Winget+a.Apt+strings.Trim(a.Ubuntu, "-")+a.Dnf+a.Pacman+a.Flatpak == "" {
		return errors.New("enter at least one id or package name, for Windows or for Linux")
	}
	return nil
}

// how says what installs the app on a Linux distribution: apt, dnf, pacman or flatpak, and what.
func (a pcApp) how(distro string, flatpakFirst bool) (string, []string) {
	kind, pkgs := "", ""
	switch distro {
	case "debian":
		kind, pkgs = "apt", a.Apt
	case "ubuntu":
		kind, pkgs = "apt", a.Apt
		if a.Ubuntu != "" {
			pkgs = strings.Trim(a.Ubuntu, "-")
		}
	case "fedora":
		kind, pkgs = "dnf", a.Dnf
	case "arch":
		kind, pkgs = "pacman", a.Pacman
	}
	if a.Flatpak != "" && (pkgs == "" || flatpakFirst) {
		return "flatpak", []string{a.Flatpak}
	}
	if pkgs == "" {
		return "", nil
	}
	return kind, strings.Fields(pkgs)
}

// wingetMore: the extra options for an app of your own.
func (a pcApp) wingetMore() []string {
	var m []string
	if a.Scope != "" {
		m = append(m, "--scope", a.Scope)
	}
	if a.Args != "" {
		m = append(m, "--custom", a.Args)
	}
	return m
}

// ---------- the settings ----------

type pcParam struct {
	ID      string     `json:"id"`
	Label   string     `json:"label"`
	Type    string     `json:"type"` // choice, many, text or zone
	Options [][]string `json:"options,omitempty"`
	Default string     `json:"default,omitempty"`
	Hint    string     `json:"hint,omitempty"`
}

// pcTweak is one change of a setting: built in (pctools_tweaks.go) or your own.
type pcTweak struct {
	ID     string `json:"id"`
	OS     string `json:"os"` // windows or linux
	Cat    string `json:"cat"`
	Name   string `json:"name"`
	What   string `json:"what"`             // exactly what it changes
	Admin  bool   `json:"admin,omitempty"`  // Windows: needs an administrator window
	Do     string `json:"do"`               // PowerShell or sh
	Undo   string `json:"undo,omitempty"`   // the way back
	NoUndo string `json:"noUndo,omitempty"` // why there is none
	// UndoAdmin: only the way back needs an administrator window.
	UndoAdmin bool      `json:"undoAdmin,omitempty"`
	Params    []pcParam `json:"params,omitempty"`
	Own       bool      `json:"own,omitempty"`
	First     bool      `json:"-"` // before the apps are installed
	Explorer  bool      `json:"-"` // Explorer shows it after a restart of Explorer
}

type pcChosen struct {
	ID     string            `json:"id"`
	Values map[string]string `json:"values,omitempty"`
}

// picked says in words what was typed or picked, for the list the script shows before it starts.
func (t pcTweak) picked(vals map[string]string) string {
	var out []string
	for _, p := range t.Params {
		v := vals[p.ID]
		if v == "" {
			continue
		}
		if len(p.Options) > 0 {
			var names []string
			for _, o := range p.Options {
				if v == o[0] || p.Type == "many" && slices.Contains(strings.Split(v, ","), o[0]) {
					names = append(names, o[1])
				}
			}
			v = strings.Join(names, ", ")
		}
		out = append(out, p.Label+": "+v+".")
	}
	return strings.Join(out, " ")
}

// value checks what was typed or picked for a setting. Lists come as a,b,c.
func (p pcParam) value(t *pcTweak, v string, zones map[string]string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		v = p.Default
	}
	bad := func(why string) error { return fmt.Errorf("%s: %s: %s", t.Name, strings.ToLower(p.Label), why) }
	known := func(x string) bool {
		return slices.ContainsFunc(p.Options, func(o []string) bool { return o[0] == x })
	}
	switch p.Type {
	case "choice":
		if !known(v) {
			return "", bad("pick one from the list")
		}
	case "many":
		if v == "" {
			return "", bad("tick at least one")
		}
		for _, x := range strings.Split(v, ",") {
			if !known(x) {
				return "", bad("pick from the list")
			}
		}
	case "zone":
		w, ok := zones[v]
		if !ok {
			return "", bad("pick a time zone from the list")
		}
		if t.OS == "windows" {
			return w, nil
		}
	default:
		if err := checkLine("it", v, 200); err != nil {
			return "", bad(err.Error())
		}
		if strings.HasPrefix(v, "-") || strings.Contains(v, `"`) || strings.HasSuffix(v, `\`) {
			return "", bad(`it can't start with -, end with \ or have " in it`)
		}
	}
	return v, nil
}

// ---------- a script ----------

// pcPick is what was ticked: a script is made from it, and a set keeps it under a name.
type pcPick struct {
	OS           string     `json:"os"` // windows or linux
	Distro       string     `json:"distro,omitempty"`
	FlatpakFirst bool       `json:"flatpakFirst,omitempty"`
	Apps         []string   `json:"apps"`
	Tweaks       []pcChosen `json:"tweaks"`
}

type pcMissing struct {
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}

type pcScript struct {
	File    string      `json:"file"`
	Text    string      `json:"text"`
	Short   string      `json:"short,omitempty"` // one line that only installs the apps
	Run     string      `json:"run"`             // how to run the downloaded file
	Plan    []string    `json:"plan"`
	Missing []pcMissing `json:"missing,omitempty"` // ticked, but this distribution doesn't have it
	Notes   []string    `json:"notes,omitempty"`
}

// pcItem: an app and how it is installed here.
type pcItem struct {
	pcApp
	kind string
	pkgs []string
}

type pcJob struct {
	title string
	pick  pcPick
	undo  bool
	apps  []pcItem
	tw    []pcTweak
	vals  []map[string]string
	now   time.Time
}

func (j *pcJob) build() (*pcScript, error) {
	s := &pcScript{Plan: []string{}}
	if !j.undo {
		for _, a := range j.apps {
			if a.kind == "" {
				s.Missing = append(s.Missing, pcMissing{a.Name, a.URL})
				continue
			}
			s.Plan = append(s.Plan, "Install "+a.Name+" ("+map[string]string{"winget": "winget: ", "apt": "apt: ", "dnf": "dnf: ", "pacman": "pacman: ", "flatpak": "Flatpak: "}[a.kind]+strings.Join(a.pkgs, " ")+")")
			if a.Note != "" {
				s.Notes = append(s.Notes, a.Name+": "+a.Note)
			}
		}
		j.apps = slices.DeleteFunc(j.apps, func(a pcItem) bool { return a.kind == "" })
	} else {
		j.apps = nil
	}
	for i := 0; i < len(j.tw); i++ {
		t := j.tw[i]
		if j.undo && t.Undo == "" {
			s.Notes = append(s.Notes, t.Name+" can't be undone here: "+cmp.Or(t.NoUndo, "it has no undo script"))
			j.tw, j.vals = slices.Delete(j.tw, i, i+1), slices.Delete(j.vals, i, i+1)
			i--
			continue
		}
		if picked := t.picked(j.vals[i]); j.undo {
			s.Plan = append(s.Plan, strings.TrimSpace("Put back: "+t.Name+". "+picked))
		} else {
			s.Plan = append(s.Plan, strings.TrimSpace(t.Name+": "+t.What+" "+picked))
		}
	}
	if len(s.Plan) == 0 {
		if len(s.Missing) > 0 || len(s.Notes) > 0 {
			return nil, errors.New("nothing you ticked can be done here: " + strings.Join(append(missingNames(s.Missing), s.Notes...), "; "))
		}
		return nil, errors.New("tick an app or a setting first")
	}
	name := fileWord(j.title)
	if j.undo {
		name += "-undo"
	}
	if j.pick.OS == "windows" {
		s.File = "s71-" + name + ".ps1"
		s.Run = `powershell -ExecutionPolicy Bypass -File "$HOME\Downloads\` + s.File + `"`
		s.Text = j.powershell(s)
		s.Short = j.shortWindows()
	} else {
		s.File = "s71-" + name + ".sh"
		s.Run = "sh ~/Downloads/" + s.File
		s.Text = j.shell(s)
		s.Short = j.shortLinux()
	}
	return s, nil
}

func missingNames(ms []pcMissing) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.Name+" isn't packaged for it")
	}
	return out
}

// fileWord makes a file name of a title: letters, digits and - only.
func fileWord(s string) string {
	s = strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 40 {
		s = strings.Trim(s[:40], "-")
	}
	return cmp.Or(s, "setup")
}

// top is the comment every script starts with.
func (j *pcJob) top(b *strings.Builder, s *pcScript) {
	fmt.Fprintf(b, "# RaidPilot, Tools: %s\n# Made on %s. It asks before it starts. It will:\n", cleanLine(cmp.Or(j.title, "set up this PC")), j.now.Format("2 January 2006, 15:04"))
	for _, p := range s.Plan {
		b.WriteString("#   - " + cleanLine(p) + "\n")
	}
	for _, m := range s.Missing {
		b.WriteString("# Not packaged for this distribution, install it yourself: " + cleanLine(strings.TrimSpace(m.Name+" "+m.URL)) + "\n")
	}
	b.WriteString("#\n# To run the saved file:\n#   " + s.Run + "\n")
}

// ---------- PowerShell ----------

const psStart = `
  $ErrorActionPreference = 'Continue'
  $result = @{ Done = @(); Had = @(); Failed = @(); Skipped = @() }
  $admin = $false
  try { $admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator) } catch { }

  Write-Host "This will change the PC $env:COMPUTERNAME, for the user $env:USERNAME:"
  foreach ($line in $plan) { Write-Host "  - $line" }
  if (-not $admin) { Write-Host 'This is not an administrator window: Windows may ask for permission, and settings that need one are skipped.' }
  if ((Read-Host 'Type y and press Enter to start') -notlike 'y*') { Write-Host 'Nothing was changed.'; return }
`

const psApps = `
  # Installs one app, unless it is there already.
  function Install-App([string]$Id, [string]$Name, [string[]]$More = @()) {
    Write-Host ''
    Write-Host "== $Name ($Id)"
    if (-not (Get-Command winget -ErrorAction SilentlyContinue)) {
      Write-Host '   winget is missing: get "App Installer" from the Microsoft Store, then run this again.'
      $result.Failed += "$Name (winget is missing)"
      return
    }
    winget list --exact --id $Id --source winget --accept-source-agreements --disable-interactivity | Out-Null
    if ($LASTEXITCODE -eq 0) { Write-Host '   Already installed.'; $result.Had += $Name; return }
    winget install --exact --id $Id --source winget --silent --accept-package-agreements --accept-source-agreements --disable-interactivity @More
    $code = $LASTEXITCODE
    if ($code -eq 0) { $result.Done += $Name; return }
    if ($code -in -1978335189, -1978335135, -1978334963, -1978334962) { Write-Host '   Already installed.'; $result.Had += $Name; return }
    if ($code -in 3010, -1978334967, -1978334965) { $result.Done += "$Name (restart Windows to finish)"; return }
    $why = switch ($code) {
      -1978335146 { 'its installer refuses an administrator window: run this again in an ordinary one' }
      -1978335212 { 'winget does not know this id' }
      -1978334971 { 'the disk is full' }
      -1978334969 { 'no internet' }
      -1978334966 { 'restart Windows, then run this again' }
      -1978334959 { 'close the app, then run this again' }
      default { 'winget error 0x{0:X8}' -f $code }
    }
    Write-Host "   Failed: $why."
    $result.Failed += "$Name ($why)"
  }
`

const psTweaks = `
  # Makes one change, and carries on if it fails.
  function Set-Up([string]$Name, [bool]$NeedsAdmin, [scriptblock]$Do) {
    Write-Host ''
    Write-Host "== $Name"
    if ($NeedsAdmin -and -not $admin) {
      Write-Host '   Skipped: it needs a PowerShell window opened with "Run as administrator".'
      $result.Skipped += "$Name (needs an administrator window)"
      return
    }
    $ErrorActionPreference = 'Stop'
    $global:LASTEXITCODE = 0
    try {
      & $Do
      if ($LASTEXITCODE -ne 0) { throw "a command ended with code $LASTEXITCODE" }
      $result.Done += $Name
    } catch {
      Write-Host "   Failed: $_"
      $result.Failed += "$Name ($_)"
    }
  }
`

// What a setting was before is noted on the PC the first time it is changed, so the undo script
// can put back what was there and not just Windows' default.
const psNotes = `
  # Notes what was there before, on this PC, for the undo script.
  $notes = Join-Path $env:LOCALAPPDATA 'S71Hub\undo'
  function Get-NoteFile([string]$Key) { Join-Path $notes (($Key -replace '[^A-Za-z0-9]+', '_') + '.json') }
  function Save-Old([string]$Key, $Value) {
    $file = Get-NoteFile $Key
    if (Test-Path -LiteralPath $file) { return } # keep the oldest
    New-Item -ItemType Directory -Force -Path $notes | Out-Null
    ConvertTo-Json -Compress -InputObject @{ Value = $Value } | Set-Content -LiteralPath $file -Encoding UTF8
  }
  function Get-Old([string]$Key) {
    $file = Get-NoteFile $Key
    if (Test-Path -LiteralPath $file) { Get-Content -LiteralPath $file -Raw -Encoding UTF8 | ConvertFrom-Json }
  }
  function Clear-Old([string]$Key) {
    $file = Get-NoteFile $Key
    if (Test-Path -LiteralPath $file) { Remove-Item -LiteralPath $file }
  }
`

const psRegistry = `
  function Set-Reg([string]$Path, [string]$Name, [int]$Value) {
    $old = $null
    if (Test-Path -LiteralPath $Path) { $old = (Get-Item -LiteralPath $Path).GetValue($Name) } else { New-Item -Path $Path -Force | Out-Null }
    Save-Old "$Path $Name" $old
    New-ItemProperty -LiteralPath $Path -Name $Name -Value $Value -PropertyType DWord -Force | Out-Null
  }
  # Puts back what was noted, or Windows' own value (none: the value is removed).
  function Undo-Reg([string]$Path, [string]$Name, $Default) {
    $note = Get-Old "$Path $Name"
    $value = if ($note) { $note.Value } else { $Default }
    if ($null -ne $value) {
      if (-not (Test-Path -LiteralPath $Path)) { New-Item -Path $Path -Force | Out-Null }
      New-ItemProperty -LiteralPath $Path -Name $Name -Value ([int]$value) -PropertyType DWord -Force | Out-Null
    } elseif (Test-Path -LiteralPath $Path) {
      Remove-ItemProperty -LiteralPath $Path -Name $Name -ErrorAction SilentlyContinue
    }
    Clear-Old "$Path $Name"
  }
`

const psEnd = `
  Write-Host ''
  if ($result.Done) { Write-Host "Done: $($result.Done -join ', ')" }
  if ($result.Had) { Write-Host "Already there: $($result.Had -join ', ')" }
  if ($result.Skipped) { Write-Host "Skipped: $($result.Skipped -join ', ')" }
  if ($result.Failed) { Write-Host "Failed: $($result.Failed -join ', ')" } else { Write-Host 'Nothing failed.' }
}
`

func (j *pcJob) powershell(s *pcScript) string {
	var b strings.Builder
	j.top(&b, s)
	b.WriteString("\n& {\n  $plan = @(\n") // one block, so half a script never starts
	for i, p := range s.Plan {
		b.WriteString("    " + psQuote(p))
		if i < len(s.Plan)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("  )\n" + psStart[1:])
	if len(j.apps) > 0 {
		b.WriteString(psApps)
	}
	all := ""
	explorer := false
	for i := range j.tw {
		all += j.body(i)
		explorer = explorer || j.tw[i].Explorer
	}
	if len(j.tw) > 0 {
		b.WriteString(psTweaks)
	}
	if strings.Contains(all, "-Old ") || strings.Contains(all, "-Reg ") {
		b.WriteString(psNotes)
	}
	if strings.Contains(all, "-Reg ") {
		b.WriteString(psRegistry)
	}
	for _, first := range []bool{true, false} {
		for i, t := range j.tw {
			if t.First == first {
				j.psTweak(&b, i)
			}
		}
		if first && len(j.apps) > 0 {
			b.WriteByte('\n')
			for _, a := range j.apps {
				b.WriteString("  Install-App " + psQuote(a.pkgs[0]) + " " + psQuote(a.Name))
				if m := a.wingetMore(); m != nil {
					b.WriteString(" " + psList(m))
				}
				b.WriteByte('\n')
			}
		}
	}
	if explorer {
		b.WriteString("\n  # Explorer shows these settings once it has started again.\n  Stop-Process -Name explorer -Force -ErrorAction SilentlyContinue\n")
	}
	b.WriteString(psEnd)
	return b.String()
}

func psList(v []string) string {
	q := make([]string, len(v))
	for i := range v {
		q[i] = psQuote(v[i])
	}
	return "@(" + strings.Join(q, ", ") + ")"
}

func (j *pcJob) body(i int) string {
	if j.undo {
		return j.tw[i].Undo
	}
	return j.tw[i].Do
}

func (j *pcJob) psTweak(b *strings.Builder, i int) {
	t, body := j.tw[i], j.body(i)
	admin := t.Admin
	if j.undo {
		admin = admin || t.UndoAdmin
	}
	fmt.Fprintf(b, "\n  # %s\n  Set-Up %s $%t {\n", cleanLine(cmp.Or(t.What, t.Name)), psQuote(t.Name), admin)
	if t.Own {
		// your own text, kept apart from the rest until it is this one's turn
		b.WriteString("    $text = @'\n" + body + "\n'@\n    & ([scriptblock]::Create($text))\n")
	} else {
		for _, p := range t.Params {
			v := j.vals[i][p.ID]
			if p.Type == "many" {
				fmt.Fprintf(b, "    $%s = %s\n", p.ID, psList(strings.Split(v, ",")))
			} else {
				fmt.Fprintf(b, "    $%s = %s\n", p.ID, psQuote(v))
			}
		}
		b.WriteString(indent(body, "    "))
	}
	b.WriteString("  }\n")
}

func indent(s, by string) string {
	var b strings.Builder
	for l := range strings.Lines(strings.Trim(s, "\n") + "\n") {
		if strings.TrimSpace(l) != "" {
			b.WriteString(by)
		}
		b.WriteString(l)
	}
	return b.String()
}

const wingetFlags = "--source winget --silent --accept-package-agreements --accept-source-agreements --disable-interactivity"

// shortWindows: the apps alone, as one line to paste into PowerShell.
func (j *pcJob) shortWindows() string {
	if len(j.apps) == 0 {
		return ""
	}
	var plain, more []string
	for _, a := range j.apps {
		if m := a.wingetMore(); m != nil {
			more = append(more, ",@("+strings.TrimSuffix(strings.TrimPrefix(psList(append([]string{a.pkgs[0]}, m...)), "@("), ")")+")")
		} else {
			plain = append(plain, psQuote(a.pkgs[0]))
		}
	}
	const has = "winget list --exact --id $i --source winget --accept-source-agreements --disable-interactivity | Out-Null; if ($LASTEXITCODE) { winget install --exact --id $i " + wingetFlags
	out := "$bad = @(); "
	if plain != nil {
		out += "foreach ($i in " + strings.Join(plain, ", ") + ") { " + has + "; if ($LASTEXITCODE) { $bad += $i } } }; "
	}
	for _, m := range more { // one with options of its own
		out += "foreach ($a in " + m + ") { $i, $o = $a; " + has + " @o; if ($LASTEXITCODE) { $bad += $i } } }; "
	}
	return out + "if ($bad) { \"Failed: $($bad -join ', ')\" } else { 'Done: nothing failed.' }"
}

// ---------- sh ----------

const flathub = "https://dl.flathub.org/repo/flathub.flatpakrepo"

const shStart = `
  if [ "$(id -u)" = 0 ] && [ -n "${SUDO_USER:-}" ]; then
    echo "Run this without sudo, as yourself: it asks for your password when it needs it."
    exit 1
  fi
  SUDO=sudo
  if [ "$(id -u)" = 0 ]; then SUDO=; fi
`

const shAsk = `  if [ "${1:-}" != --yes ]; then
    # from the terminal itself: standard input may be this script
    if ! (: </dev/tty) 2>/dev/null; then echo "There is no terminal to ask on. To start without asking, add --yes"; exit 1; fi
    exec </dev/tty
    printf 'Type y and press Enter to start: '
    read -r answer || answer=
    case $answer in [yY]*) ;; *) echo "Nothing was changed."; exit 0 ;; esac
  fi
`

const shAppsPart = `
# app NAME KIND PACKAGE...: installs what isn't there yet, and carries on if it fails.
app() {
  name=$1 kind=$2 new='' bad=''
  shift 2
  printf '\n== %s\n' "$name"
  for package do
    if "has_$kind" "$package"; then continue; fi
    new=1
    "add_$kind" "$package" || bad="$bad $package"
  done
  if [ -n "$bad" ]; then
    echo "   Failed:$bad"
    failed="$failed
  - $name ($kind:$bad)"
  elif [ -z "$new" ]; then
    echo "   Already installed."
  fi
}
`

const shTweaksPart = `
# setup NAME FUNCTION: makes one change, and carries on if it fails.
setup() {
  printf '\n== %s\n' "$1"
  (set -e; "$2")
  code=$?
  if [ "$code" -ne 0 ]; then
    echo "   Failed (code $code)."
    failed="$failed
  - $1"
  fi
}
`

const shNotesPart = `
# What was there before is noted on this PC, once, for the undo script.
notes="${XDG_STATE_HOME:-$HOME/.local/state}/s71-hub/undo"
note() { [ -e "$notes/$1" ] || { mkdir -p "$notes" && printf '%s' "$2" >"$notes/$1"; }; }
noted() { [ -e "$notes/$1" ] && cat "$notes/$1"; }
unnote() { rm -f "$notes/$1"; }
`

const shGnomePart = `
# gset SCHEMA KEY VALUE changes a GNOME setting; gback SCHEMA KEY puts it back.
gset() {
  if ! gsettings writable "$1" "$2" >/dev/null 2>&1; then echo "   This desktop has no setting $1 $2."; return 1; fi
  note "$1.$2" "$(gsettings get "$1" "$2")"
  gsettings set "$1" "$2" "$3"
}
gback() {
  if old=$(noted "$1.$2"); then gsettings set "$1" "$2" "$old" && unnote "$1.$2"; else gsettings reset "$1" "$2"; fi
}
`

// per package manager: is it there, is it installed, install it, get ready
var shManagers = map[string]struct{ cmd, has, add, ready, name string }{
	"apt": {"apt-get", `[ "$(dpkg-query -W -f='${db:Status-Status}' "$1" 2>/dev/null)" = installed ]`,
		`$SUDO env DEBIAN_FRONTEND=noninteractive apt-get install -y "$1"`, `$SUDO apt-get update || echo "   The package lists could not be updated: some apps may not be found."`, "Debian, Ubuntu and relatives"},
	"dnf":    {"dnf", `rpm -q "$1" >/dev/null 2>&1`, `$SUDO dnf install -y "$1"`, "", "Fedora"},
	"pacman": {"pacman", `pacman -Q "$1" >/dev/null 2>&1`, `$SUDO pacman -S --needed --noconfirm "$1"`, `$SUDO pacman -Syu --noconfirm || echo "   The system could not be updated: some apps may fail."`, "Arch and relatives"},
}

func (j *pcJob) shell(s *pcScript) string {
	var b strings.Builder
	kinds := map[string]bool{}
	for _, a := range j.apps {
		kinds[a.kind] = true
	}
	all := ""
	for i := range j.tw {
		all += j.body(i)
	}
	native := map[string]string{"debian": "apt", "ubuntu": "apt", "fedora": "dnf", "arch": "pacman"}[j.pick.Distro]
	if len(j.apps) == 0 {
		native = "" // settings alone don't need a package manager
	}
	if native == "pacman" && (kinds["pacman"] || kinds["flatpak"]) {
		s.Plan = append([]string{"Update the whole system first (on Arch, installing without it can break apps)"}, s.Plan...)
	}
	b.WriteString("#!/bin/sh\n")
	j.top(&b, s)
	if len(j.apps) > 0 || len(j.tw) > 0 {
		b.WriteString("\nfailed=''\n")
	}
	if len(j.apps) > 0 {
		b.WriteString(shAppsPart)
		for _, k := range []string{"apt", "dnf", "pacman"} {
			if kinds[k] {
				m := shManagers[k]
				fmt.Fprintf(&b, "has_%s() { %s; }\nadd_%s() { %s; }\n", k, m.has, k, m.add)
			}
		}
		if kinds["flatpak"] {
			b.WriteString("has_flatpak() { flatpak info \"$1\" >/dev/null 2>&1; }\nadd_flatpak() { $SUDO flatpak install --system -y --noninteractive flathub \"$1\"; }\n")
		}
	}
	if len(j.tw) > 0 {
		b.WriteString(shTweaksPart)
	}
	if strings.Contains(all, "note") || strings.Contains(all, "gset") || strings.Contains(all, "gback") {
		b.WriteString(shNotesPart)
	}
	if strings.Contains(all, "gset ") || strings.Contains(all, "gback ") {
		b.WriteString(shGnomePart)
	}
	for i := range j.tw {
		j.shTweak(&b, i)
	}

	b.WriteString("\nmain() {" + shStart)
	if native != "" {
		m := shManagers[native]
		fmt.Fprintf(&b, "  if ! command -v %s >/dev/null; then echo \"This script is for %s: this PC has no %s. Pick your distribution on the Tools page.\"; exit 1; fi\n", m.cmd, m.name, m.cmd)
	}
	b.WriteString("  echo \"This will change the PC $(uname -n), for the user $(id -un):\"\n  cat <<'PLAN'\n")
	for _, p := range s.Plan {
		b.WriteString("  - " + cleanLine(p) + "\n") // starts with a space, so it can't be the end mark
	}
	b.WriteString("PLAN\n" + shAsk)
	if native != "" && (kinds[native] || kinds["flatpak"]) && shManagers[native].ready != "" {
		b.WriteString("  " + shManagers[native].ready + "\n")
	}
	if kinds["flatpak"] {
		add := `echo "   Flatpak is missing: install it first (see https://flathub.org/setup)."`
		if native != "" {
			add = strings.ReplaceAll(shManagers[native].add, `"$1"`, "flatpak")
		}
		b.WriteString("  command -v flatpak >/dev/null || " + add + "\n  $SUDO flatpak remote-add --system --if-not-exists flathub " + flathub + "\n")
	}
	for _, a := range j.apps {
		b.WriteString("  app " + shQuote(cleanLine(a.Name)) + " " + a.kind)
		for _, p := range a.pkgs {
			b.WriteString(" " + shQuote(p))
		}
		b.WriteByte('\n')
	}
	for i, t := range j.tw {
		fmt.Fprintf(&b, "  setup %s change_%d\n", shQuote(cleanLine(t.Name)), i+1)
	}
	b.WriteString(`
  if [ -n "$failed" ]; then
    printf '\nFailed:%s\n' "$failed"
    exit 1
  fi
  printf '\nDone: nothing failed.\n'
  exit 0
}
main "$@"
`)
	return b.String()
}

func (j *pcJob) shTweak(b *strings.Builder, i int) {
	t, body := j.tw[i], j.body(i)
	fmt.Fprintf(b, "\n# %s\nchange_%d() {\n", cleanLine(t.Name+": "+t.What), i+1)
	if !t.Own {
		for _, p := range t.Params {
			b.WriteString("  " + p.ID + "=" + shQuote(j.vals[i][p.ID]) + "\n")
		}
		b.WriteString(indent(body, "  ") + "}\n")
		return
	}
	// your own text goes to a file of its own, to run on its turn: a mistake in it stops only it
	end := "S71_END"
	for slices.Contains(strings.Split(body, "\n"), end) {
		end += "_"
	}
	sh := "sh"
	if l, _, _ := strings.Cut(body, "\n"); strings.HasPrefix(l, "#!") && strings.Contains(l, "bash") {
		sh = "bash"
	}
	fmt.Fprintf(b, "  own=$(mktemp)\n  cat >\"$own\" <<'%s'\n%s\n%s\n  code=0\n  %s -e \"$own\" || code=$?\n  rm -f \"$own\"\n  return \"$code\"\n}\n", end, body, end, sh)
}

// shortLinux: the apps alone, as one line to paste into a terminal.
func (j *pcJob) shortLinux() string {
	if len(j.apps) == 0 {
		return ""
	}
	pk := map[string][]string{}
	for _, a := range j.apps {
		for _, p := range a.pkgs {
			if !slices.Contains(pk[a.kind], p) {
				pk[a.kind] = append(pk[a.kind], shWord(p))
			}
		}
	}
	native := map[string]string{"debian": "apt", "ubuntu": "apt", "fedora": "dnf", "arch": "pacman"}[j.pick.Distro]
	plain := func(s string) string {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "$SUDO", "sudo"), `"$1"`, `"$p"`)
		s, _, _ = strings.Cut(s, " || echo")
		return s
	}
	out := "bad=; "
	if native != "" {
		if r := shManagers[native].ready; r != "" {
			out += plain(r) + "; "
		}
	}
	loop := func(list []string, has, add string) {
		out += "for p in " + strings.Join(list, " ") + "; do " + plain(has) + " || " + plain(add) + ` || bad="$bad $p"; done; `
	}
	if v := pk[native]; native != "" && v != nil {
		loop(v, shManagers[native].has, shManagers[native].add)
	}
	if v := pk["flatpak"]; v != nil {
		if native != "" {
			out += "command -v flatpak >/dev/null || " + strings.ReplaceAll(plain(shManagers[native].add), `"$p"`, "flatpak") + "; "
		}
		out += "sudo flatpak remote-add --system --if-not-exists flathub " + flathub + "; "
		loop(v, `flatpak info "$p" >/dev/null 2>&1`, `sudo flatpak install --system -y --noninteractive flathub "$p"`)
	}
	return out + `echo "${bad:+Failed:$bad}"`
}
