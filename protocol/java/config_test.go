package javaadapter

import (
	"slices"
	"strings"
	"testing"

	"github.com/dm-vev/adamant/server/config"
)

func TestDefaultConfigAndConvert(t *testing.T) {
	uc := DefaultConfig()
	if uc.Java.Address != "" || !uc.Java.AuthEnabled || uc.Java.CompressionThreshold != 256 ||
		uc.Java.StatusOnly || uc.Java.Message != "" ||
		!slices.Equal(uc.Java.Protocols, []string{"all"}) || uc.Java.PrimaryProtocol != "latest" {
		t.Fatalf("DefaultConfig() = %+v", uc.Java)
	}
	var p config.Problems
	uc.Check(&p)
	if err := p.Err(false); err != nil {
		t.Fatalf("DefaultConfig().Check: %v", err)
	}
	c, err := uc.Config()
	if err != nil {
		t.Fatalf("DefaultConfig().Config(): %v", err)
	}
	if len(c.Protocols) != 5 || c.Protocols[0].Number != 775 || c.Protocols[1].Number != 776 || c.Protocols[2].Number != 777 ||
		c.Protocols[3].Number != 778 || c.Protocols[4].Number != 779 ||
		c.Primary == nil || c.Primary.Number != 779 {
		t.Fatalf("default protocols = %v primary = %v", c.Protocols, c.Primary)
	}

	uc.Java.Address = ":25565"
	uc.Java.AuthEnabled = false
	uc.Java.CompressionThreshold = 0
	uc.Java.Protocols = []string{"776", "26.1.2"}
	uc.Java.PrimaryProtocol = "26.2"
	uc.Java.StatusOnly = true
	uc.Java.Message = "Use Bedrock."
	c, err = uc.Config()
	if err != nil {
		t.Fatalf("Config(): %v", err)
	}
	if c.Address != ":25565" || c.AuthEnabled || c.CompressionThreshold != 0 || !c.StatusOnly || c.Message != "Use Bedrock." ||
		len(c.Protocols) != 2 || c.Protocols[0].Number != 775 || c.Protocols[1].Number != 776 || c.Primary.Number != 776 {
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

func TestJavaProtocolsConfig(t *testing.T) {
	for _, tc := range []struct {
		name      string
		protocols []string
		primary   string
		wantNums  []int32
		wantPrim  int32
		wantErr   string
	}{
		{"defaults", []string{"all"}, "latest", []int32{775, 776, 777, 778, 779}, 779, ""},
		{"empty_allows_all", nil, "", []int32{775, 776, 777, 778, 779}, 779, ""},
		{"empty_with_explicit_primary", nil, "26.1.1", []int32{775}, 775, ""},
		{"dedup_and_sort", []string{"26.3", "26.1", "26.1.2", "776"}, "latest", []int32{775, 776, 777}, 777, ""},
		{"pinned_primary", []string{"26.1", "26.2"}, "26.1.2", []int32{775, 776}, 775, ""},
		{"bad_protocol", []string{"26.0"}, "latest", nil, 0, "Java.Protocols"},
		{"bad_primary", []string{"all"}, "1.26.3", nil, 0, "Java.PrimaryProtocol"},
		{"primary_not_in_protocols", []string{"26.1", "26.2"}, "26.3", nil, 0, "want one of Java.Protocols"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uc := DefaultConfig()
			uc.Java.Protocols = tc.protocols
			uc.Java.PrimaryProtocol = tc.primary
			var p config.Problems
			uc.Check(&p)
			checkErr := p.Err(false)
			cfg, cfgErr := uc.Config()
			if tc.wantErr != "" {
				if checkErr == nil || !strings.Contains(checkErr.Error(), tc.wantErr) {
					t.Fatalf("Check err = %v, want substring %q", checkErr, tc.wantErr)
				}
				if cfgErr == nil {
					t.Fatalf("Config err = nil, want error")
				}
				return
			}
			if checkErr != nil {
				t.Fatalf("Check err = %v, want nil", checkErr)
			}
			if cfgErr != nil {
				t.Fatalf("Config err = %v, want nil", cfgErr)
			}
			var gotNums []int32
			for _, pr := range cfg.Protocols {
				gotNums = append(gotNums, pr.Number)
			}
			if !slices.Equal(gotNums, tc.wantNums) || cfg.Primary.Number != tc.wantPrim {
				t.Fatalf("got protocols=%v primary=%d, want %v primary=%d", gotNums, cfg.Primary.Number, tc.wantNums, tc.wantPrim)
			}
		})
	}
}
