package session_test

import (
	"os"
	"os/exec"
	"testing"
)

// TestGoldenScenariosOf2259 runs the golden scenarios of the session for a
// client of 2259 under the primary 2193, each in a process of its own
// whose goldenProtocol is 2259, against testdata/golden/v2259: the same
// scenes, the session's packets as they go to such a client, of the model
// as they are, with 2259's tables of content.
func TestGoldenScenariosOf2259(t *testing.T) {
	if os.Getenv("GOLDEN_CHILD") != "" {
		return
	}
	readGoldenSnapshots(t)
	for _, name := range scenariosOf2225 {
		t.Run(name, func(t *testing.T) {
			args := []string{"-test.run=^" + name + "$", "-test.count=1", "-test.timeout=5m"}
			if *updateSnapshots {
				args = append(args, "-update-snapshots")
			}
			cmd := exec.Command(os.Args[0], args...)
			cmd.Env = append(os.Environ(), "GOLDEN_CHILD="+name, "GOLDEN_PROTOCOL=2259")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s for 2259 in a process of its own: %v\n%s", name, err, out)
			}
		})
	}
}

// TestGoldenScenariosOfPrimary2259 runs the golden scenarios of
// scenariosOf2225 under the primary 2259, for clients of 2193, 2225 and 2259,
// each in a process of its own, against testdata/golden/primary2259/v2193,
// v2225 and v2259: the session speaks 2259 and uses its features, as
// PrimaryProtocol = "1.26.70" has it.
func TestGoldenScenariosOfPrimary2259(t *testing.T) {
	if os.Getenv("GOLDEN_CHILD") != "" {
		return
	}
	readGoldenSnapshots(t)
	for _, client := range []string{"2193", "2225", "2259"} {
		for _, name := range scenariosOf2225 {
			t.Run(client+"/"+name, func(t *testing.T) {
				args := []string{"-test.run=^" + name + "$", "-test.count=1", "-test.timeout=5m"}
				if *updateSnapshots {
					args = append(args, "-update-snapshots")
				}
				cmd := exec.Command(os.Args[0], args...)
				cmd.Env = append(os.Environ(), "GOLDEN_CHILD="+name, "GOLDEN_PRIMARY=2259", "GOLDEN_PROTOCOL="+client)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s for %s under the primary 2259 in a process of its own: %v\n%s", name, client, err, out)
				}
			})
		}
	}
}

// TestGoldenServerScenariosOfPrimary2259 runs the golden scenarios of a
// server.Server of serverScenariosOfPrimary2225 under the default config,
// which allows all protocols and speaks the newest, 2259, for clients of
// 2193, 2225 and 2259, each in a process of its own, against
// testdata/golden/primary2259/v2193, v2225 and v2259: a member joins, the
// logins are refused or taken, and an operator joins, each with the commands
// of its level.
func TestGoldenServerScenariosOfPrimary2259(t *testing.T) {
	if os.Getenv("GOLDEN_CHILD") != "" {
		return
	}
	readGoldenSnapshots(t)
	for _, client := range []string{"2193", "2225", "2259"} {
		for _, name := range serverScenariosOfPrimary2225 {
			t.Run(client+"/"+name, func(t *testing.T) {
				args := []string{"-test.run=^" + name + "$", "-test.count=1", "-test.timeout=5m"}
				if *updateSnapshots {
					args = append(args, "-update-snapshots")
				}
				cmd := exec.Command(os.Args[0], args...)
				cmd.Env = append(os.Environ(), "GOLDEN_CHILD="+name, "GOLDEN_PRIMARY=2259", "GOLDEN_PROTOCOL="+client)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s for %s under the default config in a process of its own: %v\n%s", name, client, err, out)
				}
			})
		}
	}
}
