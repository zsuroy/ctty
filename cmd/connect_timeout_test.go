package cmd

import (
	"testing"
	"time"
)

func TestConnectTimeoutOverride(t *testing.T) {
	orig := sftpConnectTimeoutFlag
	t.Cleanup(func() { sftpConnectTimeoutFlag = orig })

	tests := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"", 0, false},
		{"5", 5 * time.Second, false},
		{"30s", 30 * time.Second, false},
		{"1m", time.Minute, false},
		{"0", 0, true},
		{"none", 0, true},
		{"abc", 0, true},
		{"-3", 0, true},
	}
	for _, tt := range tests {
		sftpConnectTimeoutFlag = tt.in
		got, err := connectTimeoutOverride()
		if (err != nil) != tt.wantErr {
			t.Fatalf("%q: err = %v, wantErr %v", tt.in, err, tt.wantErr)
		}
		if got != tt.want {
			t.Fatalf("%q: got %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestConnectTimeoutFlagRegistered(t *testing.T) {
	for _, name := range []string{"sftp", "put", "get", "scp"} {
		c, _, err := RootCmd.Find([]string{name})
		if err != nil || c == nil {
			t.Fatalf("command %s not found: %v", name, err)
		}
		if c.Flags().Lookup("connect-timeout") == nil && c.PersistentFlags().Lookup("connect-timeout") == nil {
			t.Fatalf("%s is missing --connect-timeout", name)
		}
	}
	sub, _, err := RootCmd.Find([]string{"sftp", "ls"})
	if err != nil {
		t.Fatalf("sftp ls: %v", err)
	}
	if sub.InheritedFlags().Lookup("connect-timeout") == nil {
		t.Fatal("sftp subcommands must inherit --connect-timeout")
	}
}
