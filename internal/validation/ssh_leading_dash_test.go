package validation

import "testing"

// A Host alias beginning with '-' is legal in ssh_config but is parsed as an
// option when ctty hands it to the ssh CLI, so it must never be accepted by
// the add/edit validation boundary.
func TestValidateHostNameRejectsLeadingDash(t *testing.T) {
	bad := []string{
		"-",
		"-oBatchMode=yes",
		"-oProxyCommand=curl+evil",
		"-F/etc/passwd",
		"-i/tmp/attacker_key",
	}
	for _, name := range bad {
		if ValidateHostName(name) {
			t.Errorf("ValidateHostName(%q) = true, want false (would be parsed as an ssh option)", name)
		}
		if err := ValidateHost(name, "10.0.0.1", "22", ""); err == nil {
			t.Errorf("ValidateHost(%q, ...) = nil, want error", name)
		}
	}

	good := []string{"web1", "my-host", "prod_01", "a-b-c", "host-2"}
	for _, name := range good {
		if !ValidateHostName(name) {
			t.Errorf("ValidateHostName(%q) = false, want true", name)
		}
	}
}
