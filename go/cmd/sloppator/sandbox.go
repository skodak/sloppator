package main

import (
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

// systemRoot is another folder in the tests.
var systemRoot = "/"

// inSandbox: this is the Agent Sandbox of mlx-serve, a Linux VM. mlx-serve writes
// /.vz-init into every one and starts it with that.
func inSandbox() bool {
	_, err := os.Stat(filepath.Join(systemRoot, ".vz-init"))
	return err == nil
}

// sandboxDir is the default stash there, "" for the usual one: in the folder that is on the
// Mac, as "Reset Sandbox" deletes all else. Not named just sloppator, as a download or a
// git checkout is. A stash that is in the usual place already stays the default.
func sandboxDir(usual string) string {
	workspace := filepath.Join(systemRoot, "workspace")
	if fi, err := os.Stat(workspace); !inSandbox() || err != nil || !fi.IsDir() {
		return ""
	}
	if _, err := os.Stat(filepath.Join(usual, "config.json")); err == nil {
		return ""
	}
	return filepath.Join(workspace, "sloppator-stash")
}

// sandboxHost is the address of the Mac seen from that sandbox, else "".
func sandboxHost() string {
	if !inSandbox() {
		return ""
	}
	routes, err := os.ReadFile(filepath.Join(systemRoot, "proc/net/route"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(routes), "\n") {
		// Iface Destination Gateway …, the addresses as little-endian hex.
		f := strings.Fields(line)
		if len(f) < 3 || f[1] != "00000000" || f[2] == "00000000" {
			continue
		}
		if b, err := hex.DecodeString(f[2]); err == nil && len(b) == 4 {
			return net.IPv4(b[3], b[2], b[1], b[0]).String()
		}
	}
	return "" // its network is off
}

// setUpSandbox gives a new stash in that sandbox what works there: mlx-serve is on the Mac,
// and only ports open to other machines come through to its localhost.
func setUpSandbox(out io.Writer, cfg *config.Config) (*config.Config, error) {
	host := sandboxHost()
	if host == "" {
		return cfg, nil
	}
	n, err := cfg.Update(func(c *config.Config) error {
		if err := c.SetEndpoint(host); err != nil {
			return err
		}
		return c.SetListen("0.0.0.0")
	})
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(out, "This is the sandbox of mlx-serve, so the new stash uses mlx-serve at %s\n", n.Endpoint)
	return n, nil
}

// checkStart looks at the database before anything is written to it: the VM is often stopped
// with everything in it still running, and work on a damaged one makes it worse.
func checkStart(st *store.Store) error {
	if err := st.Check(); err != nil {
		return fmt.Errorf("the database is damaged, so Sloppator does not start: %w\n"+
			"Make a copy of %s before you try anything; the images in it are ordinary files", err, st.Dir)
	}
	fmt.Fprintln(os.Stderr, "database checked: no damage")
	return nil
}
