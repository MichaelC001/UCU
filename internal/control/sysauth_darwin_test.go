//go:build darwin

package control

import "testing"

func TestParseAuthLog(t *testing.T) {
	const osascript = "/usr/bin/osascript"
	for _, tc := range []struct {
		name string
		log  string
		path string
		want authOutcome
	}{
		{"authd accepted for requester", "2026-11-29 04:43:41.000 Df authd[123] Succeeded authorizing right 'system.privilege.admin' by client '/usr/libexec/security_authtrampoline' [888] for authorization created by '/usr/bin/osascript' [777]\n", osascript, authAccepted},
		{"authd accepted for unrelated mdmclient ignored", "2026-12-18 16:59:38.928 Df authd[710] Succeeded authorizing right 'com.apple.ServiceManagement.daemons.modify' by client '/usr/libexec/mdmclient' [55349] for authorization created by '/usr/libexec/mdmclient' [55349]\n", osascript, authUnknown},
		{"software update accepted", "2026-10-31 04:43:41.000 Df SoftwareUpdateSettingsExtension[456] authenticationSuccessful\n", "", authAccepted},
		{"authd denied", "2026-11-29 04:43:41.000 Df authd[123] Evaluate denied for right\n", osascript, authDenied},
		{"coreautha rejected", "2026-10-30 10:00:00.000 Df coreautha[789] PasscodeRejected\n", osascript, authDenied},
		{"denied then user typed right password", "Evaluate denied\nSucceeded authorizing right 'system.privilege.admin' by client '/usr/bin/osascript' [777]\n", osascript, authDenied},
		{"authd cancelled for requester", "2026-11-29 04:43:41.000 Df authd[123] Failed to authorize right 'system.privilege.admin' by client '/usr/bin/osascript' [777] (-60006)\n", osascript, authCancelled},
		{"coreauthd cancelled", "2026-11-29 04:43:41.000 Df coreauthd[234] LAErrorUserCancel err = -2\n", osascript, authCancelled},
		{"coreauthd unrelated connection cancel ignored", "2026-12-18 17:00:06.170 Df coreauthd[22988] invalidated because the client process (pid 46135) either cancelled the connection or exited\n", osascript, authUnknown},
		{"unrelated output", "Filtering the log data using ...\n", osascript, authUnknown},
	} {
		if got := parseAuthLog(tc.log, tc.path); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}
}
