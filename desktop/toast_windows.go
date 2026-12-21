package main

// Windows notifications ("toasts") through Windows PowerShell's access to the notification API,
// under the app's own name (registered in setupRegistry). A Copy button opens an s71hub: link,
// which Windows hands to this app; the running copy puts the item on the clipboard.

import (
	"encoding/base64"
	"encoding/xml"
	"log"
	"os/exec"
	"strings"
	"syscall"
	"unicode/utf16"

	"s71desk/core"
)

const appID = "S71Hub" // AppUserModelID

func xmlText(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func toastXML(n core.Note) string {
	if n.Code != "" && n.CopyID != "" {
		return codeToastXML(n)
	}
	var b strings.Builder
	b.WriteString(`<toast activationType="protocol" launch="s71hub:open"><visual><binding template="ToastGeneric">`)
	b.WriteString(`<text>` + xmlText(n.Title) + `</text>`)
	if n.Body != "" {
		b.WriteString(`<text>` + xmlText(n.Body) + `</text>`)
	}
	b.WriteString(`</binding></visual>`)
	if n.CopyID != "" {
		label := n.CopyLabel
		if label == "" {
			label = "Copy"
		}
		b.WriteString(`<actions><action content="` + xmlText(label) + `" activationType="protocol" arguments="s71hub:copy?id=` + xmlText(n.CopyID) + `"/></actions>`)
	}
	b.WriteString(`<audio src="ms-winsoundevent:Notification.Default"/></toast>`)
	return b.String()
}

// codeToastXML is a one-time code delivered from another device: its own look, the code
// large and spaced for reading, and it stays on screen (as a reminder does) until Copy code
// or Dismiss is pressed, so a code isn't missed.
func codeToastXML(n core.Note) string {
	from := n.From
	if from == "" {
		from = "another device"
	}
	var b strings.Builder
	b.WriteString(`<toast scenario="reminder" activationType="protocol" launch="s71hub:open"><visual><binding template="ToastGeneric">`)
	b.WriteString(`<text>One-time code delivered</text>`)
	b.WriteString(`<text>` + xmlText(spaceCode(n.Code)) + `</text>`)
	b.WriteString(`<text>From ` + xmlText(from) + ` · it expires in a few minutes</text>`)
	b.WriteString(`</binding></visual><actions>`)
	b.WriteString(`<action content="Copy code" activationType="protocol" arguments="s71hub:copy?id=` + xmlText(n.CopyID) + `"/>`)
	b.WriteString(`<action content="Dismiss" activationType="system" arguments="dismiss"/>`)
	b.WriteString(`</actions><audio src="ms-winsoundevent:Notification.IM"/></toast>`)
	return b.String()
}

// spaceCode makes a code easier to read: "482913" → "482 913", "12345678" → "1234 5678".
func spaceCode(c string) string {
	r := []rune(c)
	switch {
	case len(r) == 6:
		return string(r[:3]) + " " + string(r[3:])
	case len(r) == 8:
		return string(r[:4]) + " " + string(r[4:])
	}
	return c
}

// notify shows a notification. It runs PowerShell hidden; it takes about a second.
func notify(n core.Note) {
	x := base64.StdEncoding.EncodeToString([]byte(toastXML(n)))
	script := `$ErrorActionPreference='Stop'
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] > $null
$d = New-Object Windows.Data.Xml.Dom.XmlDocument
$d.LoadXml([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('` + x + `')))
$t = New-Object Windows.UI.Notifications.ToastNotification $d
$t.ExpirationTime = [DateTimeOffset]::Now.AddMinutes(10)
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('` + appID + `').Show($t)`
	u := utf16.Encode([]rune(script))
	enc := make([]byte, len(u)*2)
	for i, c := range u {
		enc[2*i], enc[2*i+1] = byte(c), byte(c>>8)
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-WindowStyle", "Hidden",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(enc))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	go func() {
		if out, err := cmd.CombinedOutput(); err != nil {
			log.Printf("notification: %v %s", err, out)
		}
	}()
}
