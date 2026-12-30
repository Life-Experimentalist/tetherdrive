package main

import (
	"strings"
	"testing"
)

func TestWifiNote(t *testing.T) {
	if s := wifiNote(38, true); !strings.Contains(s, "38%") {
		t.Errorf("weak Wi-Fi is not named: %q", s)
	}
	for _, s := range []string{wifiNote(50, true), wifiNote(0, false)} {
		if s != "" {
			t.Errorf("a note without weak Wi-Fi: %q", s)
		}
	}
	if _, ok := signalQuality(make([]byte, 100)); ok {
		t.Error("a short answer from Windows was read")
	}
	q, ok := wifiSignal()
	t.Log("signal here:", q, ok)
}
