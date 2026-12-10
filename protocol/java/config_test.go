package javaadapter

import (
	"testing"

	"github.com/dm-vev/adamant/server/config"
)

func TestDefaultConfigAndConvert(t *testing.T) {
	uc := DefaultConfig()
	if uc.Java.Address != "" || !uc.Java.AuthEnabled || uc.Java.CompressionThreshold != 256 || uc.Java.StatusOnly || uc.Java.Message != "" {
		t.Fatalf("DefaultConfig() = %+v", uc.Java)
	}
	var p config.Problems
	uc.Check(&p)
	if err := p.Err(false); err != nil {
		t.Fatalf("DefaultConfig().Check: %v", err)
	}
	uc.Java.Address = ":25565"
	uc.Java.AuthEnabled = false
	uc.Java.CompressionThreshold = 0
	uc.Java.StatusOnly = true
	uc.Java.Message = "Use Bedrock."
	c := uc.Config()
	if c.Address != ":25565" || c.AuthEnabled || c.CompressionThreshold != 0 || !c.StatusOnly || c.Message != "Use Bedrock." {
		t.Fatalf("Config() = %+v", c)
	}
}

func TestUserConfigCheck(t *testing.T) {
	for _, tc := range []struct {
		addr   string
		thresh int
		wantOK bool
	}{
		{"", 256, true},
		{":25565", -1, true},
		{":25565", 0, true},
		{":25565", 256, true},
		{":25565", -2, false},
		{"bad-addr", 256, false},
	} {
		uc := DefaultConfig()
		uc.Java.Address = tc.addr
		uc.Java.CompressionThreshold = tc.thresh
		var p config.Problems
		uc.Check(&p)
		err := p.Err(false)
		if (err == nil) != tc.wantOK {
			t.Errorf("addr=%q thresh=%d: err=%v, wantOK=%t", tc.addr, tc.thresh, err, tc.wantOK)
		}
	}
}
