package tui

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"github.com/leogr/yoloctl/internal/config"
)

func TestReviewForgetBindsTheOpenWindowDisk(t *testing.T) {
	window := layoutModel(t, config.LayoutSaveOnSwitchOrQuit)
	keptTab(t, window, attachCoder)
	window.saveLayout("dev")

	// dev is recreated before the old window opens the picker. A window on
	// the new disk has already saved a distinguishable two-tab arrangement.
	spaceDiskID = func(string) (string, error) { return diskB, nil }
	replacement := layoutModel2(t, window)
	replacement.restoreLayout("dev")
	keptTab(t, replacement, logsCoder)
	keptTab(t, replacement, chatDev)
	replacement.saveLayout("dev")

	before := make(map[string][]byte)
	for _, disk := range []string{diskA, diskB} {
		path, err := layoutFilePath("dev", disk)
		if err != nil {
			t.Fatal(err)
		}
		before[path], err = os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
	}
	listNow(t, window)
	window.pickerClickButton(pickerDelete)
	if window.spacePicker != nil && window.spacePicker.deleting {
		window.pickerClickButton(pickerDelete)
	}
	for path, want := range before {
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("forget from the old window changed %s: %v", path, err)
		}
	}
	if window.layoutDisk != diskA || len(window.tabs.Tabs) != 1 {
		t.Fatal("forget moved the old window or changed its tabs")
	}
}

func TestReviewForgetWithUnsavedTabs(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode string
	}{
		{"quit", config.LayoutSaveOnSwitchOrQuit},
		{"pending autosave", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := layoutModel(t, tc.mode)
			keptTab(t, m, attachCoder)
			m.saveLayout("dev")
			keptTab(t, m, logsCoder)
			if tc.mode == "" && m.syncLayoutSave() == nil {
				t.Fatal("second tab did not schedule an autosave")
			}
			listNow(t, m)
			m.pickerClickButton(pickerDelete)
			m.pickerClickButton(pickerDelete)
			path, err := layoutFilePath("dev", diskA)
			if err != nil {
				t.Fatal(err)
			}
			assertForgotten := func() {
				t.Helper()
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("the forgotten file is back without a later edit: %v", err)
				}
			}
			assertForgotten()
			m.closeSpacePicker()
			if tc.mode == "" {
				m.layoutSaveTick(layoutSaveMsg{m.spaceGeneration})
			} else {
				m.saveLayout("dev") // ordinary save on switch or Ctrl+D
			}
			assertForgotten()
			if len(m.tabs.Tabs) != 2 {
				t.Fatalf("forget left %d open tabs, want 2", len(m.tabs.Tabs))
			}
			keptTab(t, m, chatDev)
			m.saveLayout("dev")
			l, err := readLayoutFile("dev", diskA)
			if err != nil || l == nil || len(l.Tabs) != 3 {
				t.Fatalf("a change after forget should save three tabs: %+v, %v", l, err)
			}
		})
	}
}
