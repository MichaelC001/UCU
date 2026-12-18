//go:build darwin

package control

import "testing"

func TestAuthStateStreamingFilter(t *testing.T) {
	const osascript = "/usr/bin/osascript"
	for _, tc := range []struct {
		name   string
		owner  string
		path   string
		pid    int
		strict bool
		lines  []string
		want   authOutcome
	}{
		{
			name:   "authd accepted for exact requester path and pid",
			owner:  "SecurityAgent",
			path:   osascript,
			pid:    777,
			strict: true,
			lines:  []string{"2026-11-29 04:43:41.000 Df authd[123] Succeeded authorizing right 'system.privilege.admin' by client '/usr/libexec/security_authtrampoline' [888] for authorization created by '/usr/bin/osascript' [777]"},
			want:   authAccepted,
		},
		{
			name:   "authd accepted for unrelated mdmclient ignored",
			owner:  "SecurityAgent",
			path:   osascript,
			pid:    777,
			strict: true,
			lines:  []string{"2026-12-18 16:59:38.928 Df authd[710] Succeeded authorizing right 'com.apple.ServiceManagement.daemons.modify' by client '/usr/libexec/mdmclient' [55349] for authorization created by '/usr/libexec/mdmclient' [55349]"},
			want:   authUnknown,
		},
		{
			name:   "concurrent second instance of same binary with different pid ignored",
			owner:  "SecurityAgent",
			path:   osascript,
			pid:    777,
			strict: true,
			lines:  []string{"2026-12-18 17:01:00.000 Df authd[710] Succeeded authorizing right 'system.privilege.admin' by client '/usr/bin/osascript' [999] for authorization created by '/usr/bin/osascript' [999]"},
			want:   authUnknown,
		},
		{
			name:   "unattributed Evaluate denied never promotes to authDenied",
			owner:  "SecurityAgent",
			path:   osascript,
			pid:    777,
			strict: false,
			lines:  []string{"2026-11-29 04:43:41.000 Df authd[123] Evaluate denied for right"},
			want:   authUnknown,
		},
		{
			name:   "unattributed Evaluate denied blocks strict save even with accept",
			owner:  "SecurityAgent",
			path:   osascript,
			pid:    777,
			strict: true,
			lines: []string{
				"Evaluate denied",
				"Succeeded authorizing right 'system.privilege.admin' by client '/usr/bin/osascript' [777]",
			},
			want: authUnknown,
		},
		{
			name:   "unattributed Evaluate denied does not break attributed non-strict accept",
			owner:  "SecurityAgent",
			path:   osascript,
			pid:    777,
			strict: false,
			lines: []string{
				"Evaluate denied",
				"Succeeded authorizing right 'system.privilege.admin' by client '/usr/bin/osascript' [777]",
			},
			want: authAccepted,
		},
		{
			name:   "unattributed authenticationSuccessful rejected even for System Settings",
			owner:  "System Settings",
			path:   "/System/Applications/System Settings.app/Contents/MacOS/System Settings",
			pid:    500,
			strict: true,
			lines:  []string{"2026-10-31 04:43:41.000 Df SoftwareUpdateSettingsExtension[456] authenticationSuccessful"},
			want:   authUnknown,
		},
		{
			name:   "unattributed authenticationSuccessful ignored for SecurityAgent",
			owner:  "SecurityAgent",
			path:   osascript,
			pid:    777,
			strict: true,
			lines:  []string{"2026-10-31 04:43:41.000 Df SoftwareUpdateSettingsExtension[456] authenticationSuccessful"},
			want:   authUnknown,
		},
		{
			name:   "authd cancelled for exact requester",
			owner:  "SecurityAgent",
			path:   osascript,
			pid:    777,
			strict: true,
			lines:  []string{"2026-11-29 04:43:41.000 Df authd[123] Failed to authorize right 'system.privilege.admin' by client '/usr/bin/osascript' [777] (-60006)"},
			want:   authCancelled,
		},
		{
			name:   "coreauthd rejected for exact pid",
			owner:  "coreautha",
			path:   "/Applications/Test.app/Contents/MacOS/Test",
			pid:    65526,
			strict: false,
			lines:  []string{"2026-12-18 16:01:02.464 Df coreautha[1404] PasscodeRejected for PID:65526"},
			want:   authDenied,
		},
		{
			name:   "coreauthd rejected for different pid ignored",
			owner:  "coreautha",
			path:   "/Applications/Test.app/Contents/MacOS/Test",
			pid:    65526,
			strict: false,
			lines:  []string{"2026-12-18 16:01:02.464 Df coreautha[1404] PasscodeRejected for PID:99999"},
			want:   authUnknown,
		},
		{
			name:   "coreauthd unrelated connection cancel ignored",
			owner:  "coreautha",
			path:   osascript,
			pid:    777,
			strict: true,
			lines:  []string{"2026-12-18 17:00:06.170 Df coreauthd[22988] invalidated because the client process (pid 46135) either cancelled the connection or exited"},
			want:   authUnknown,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := authState{owner: tc.owner, requesterPath: tc.path, requesterPID: tc.pid}
			for _, line := range tc.lines {
				st.observe(line)
			}
			if got := st.outcome(tc.strict); got != tc.want {
				t.Errorf("got %d, want %d", got, tc.want)
			}
		})
	}
}
