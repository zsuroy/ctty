package connectivity

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zsuroy/ctty/internal/config"
)

// A legacy/imported alias starting with '-' must not be parsed as an ssh
// option when ctty shells out to ssh. The '--' end-of-options marker keeps the
// alias in destination position.
func TestPingExternalCommandEndsOptionsWithDoubleDash(t *testing.T) {
	record := filepath.Join(t.TempDir(), "ssh-argv.txt")
	installFakeSSH(t, record)

	pm := NewPingManager(2*time.Second, "")
	alias := "-oBatchMode=yes"
	res := pm.PingHost(context.Background(), config.SSHHost{Name: alias, ProxyJump: "bastion"})
	if res.Status != StatusOnline {
		t.Fatalf("fake ssh returned status %v (err=%v), want Online", res.Status, res.Error)
	}
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("read recorded argv: %v", err)
	}
	args := strings.Split(string(data), "\n")
	found := false
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--" && args[i+1] == alias {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected '-- %q' in ssh argv, got %q", alias, args)
	}
}
