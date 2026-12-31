package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/zettawlab/aicli/internal/version"
)

func TestUpdateAlert(t *testing.T) {
	a := fullApp(t)
	a.width, a.height = 100, 40
	before := a.View()
	if strings.Contains(before, "is available") {
		t.Fatal("an alert without an update")
	}
	a.Update(newVersionMsg("v9.0.0"))
	if a.NewVersion() != "v9.0.0" {
		t.Errorf("NewVersion() = %q", a.NewVersion())
	}
	out := a.View()
	wantIn(t, out, "v9.0.0 is available · run zettaw upgrade")
	if lipgloss.Height(out) != lipgloss.Height(before) {
		t.Error("the alert changes the layout's height")
	}
	a.height = 20 // too short for the heading
	wantIn(t, a.View(), "v9.0.0 is out")
}

func TestUpdateCheckIsSkipped(t *testing.T) {
	defer func(v string) { version.Version = v }(version.Version)
	version.Version = "v1.1.8-3-gabc-dirty"
	if checkUpdateCmd() != nil {
		t.Error("a development build looks for updates")
	}
	version.Version = "1.1.8"
	if checkUpdateCmd() == nil {
		t.Error("a release does not look for updates")
	}
	t.Setenv("ZETTAW_NO_UPDATE_CHECK", "1")
	if checkUpdateCmd() != nil {
		t.Error("ZETTAW_NO_UPDATE_CHECK is ignored")
	}
}
