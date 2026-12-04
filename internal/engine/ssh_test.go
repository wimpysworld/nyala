package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestSSHProxyLaunchFlagsOverrideAmbientProxy covers T2: SetSSHProxy must emit
// socks5://127.0.0.1:<port>, <-loopback>, and disable_non_proxied_udp,
// overriding ambient proxy environment variables (including malformed ones).
func TestSSHProxyLaunchFlagsOverrideAmbientProxy(t *testing.T) {
	clearProxyEnv(t, map[string]string{
		"HTTPS_PROXY": "http://user:pass@corp-proxy.example:3128",
		"HTTP_PROXY":  "http://corp-proxy.example:3128",
		"NO_PROXY":    "localhost,127.0.0.1,.internal",
	})

	e := New("")
	e.SetSSHProxy("127.0.0.1:41234")
	if e.proxyErr != nil {
		t.Fatalf("proxyErr after SetSSHProxy = %v, want nil", e.proxyErr)
	}

	cfg := allocatorConfig{
		execPath:             "chromium",
		profileDir:           filepath.Join(t.TempDir(), "ssh-profile"),
		surfaceWidth:         1280,
		surfaceHeight:        720,
		scale:                1,
		proxy:                e.proxy,
		disableNonProxiedUDP: e.disableNonProxiedUDP,
		exclusiveProfile:     e.exclusiveProfile,
	}
	argv := sharedArgv(launchFlags(cfg), cfg.profileDir)
	for _, want := range []string{
		"--proxy-server=socks5://127.0.0.1:41234",
		"--proxy-bypass-list=<-loopback>",
		"--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
	} {
		if !slices.Contains(argv, want) {
			t.Errorf("sharedArgv %v missing %q", argv, want)
		}
	}
	for _, arg := range argv {
		if strings.Contains(arg, "corp-proxy") || strings.Contains(arg, ".internal") {
			t.Errorf("sharedArgv leaked ambient proxy setting in %q", arg)
		}
	}

	// Without SetSSHProxy the WebRTC flag must not be emitted.
	plainArgv := sharedArgv(launchFlags(allocatorConfig{surfaceWidth: 800, surfaceHeight: 600, scale: 1}), cfg.profileDir)
	if hasArg(plainArgv, "--force-webrtc-ip-handling-policy") {
		t.Errorf("plain sharedArgv unexpectedly contains WebRTC policy flag: %v", plainArgv)
	}

	// Malformed ambient proxy URL must be cleared by SetSSHProxy so launch
	// proceeds to the browser with the SSH SOCKS5 flags.
	clearProxyEnv(t, map[string]string{"HTTPS_PROXY": "://malformed-ambient-proxy"})
	malformed := New("")
	if malformed.proxyErr == nil {
		t.Fatal("expected malformed HTTPS_PROXY to record proxyErr before SetSSHProxy")
	}
	malformed.SetSSHProxy("127.0.0.1:45555")
	if malformed.proxyErr != nil {
		t.Fatalf("SetSSHProxy did not clear ambient proxyErr: %v", malformed.proxyErr)
	}

	if runtime.GOOS != "windows" {
		// Verify real launch wiring on both persistent and --private paths.
		for _, private := range []bool{false, true} {
			name := "persistent"
			if private {
				name = "private"
			}
			t.Run(name, func(t *testing.T) {
				profileDir := filepath.Join(t.TempDir(), "ssh-host")
				gotArgv, _ := recordLaunchArgv(t, func(eng *ChromiumEngine) {
					if !private {
						if err := eng.SetSSHProfileDir(profileDir, "alice@devbox"); err != nil {
							t.Fatalf("SetSSHProfileDir: %v", err)
						}
					}
					eng.SetSSHProxy("127.0.0.1:49152")
				})
				for _, want := range []string{
					"--proxy-server=socks5://127.0.0.1:49152",
					"--proxy-bypass-list=<-loopback>",
					"--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
				} {
					if !slices.Contains(gotArgv, want) {
						t.Errorf("launch(%s) argv %v missing %q", name, gotArgv, want)
					}
				}
			})
		}
	}
}

// TestSSHProfileIsolationAndSanitisation covers T2: default --ssh profiles are
// host-scoped under XDG_DATA_HOME or ~/.local/share, ignore NYALA_PROFILE,
// honour explicit --profile, append Brave/Edge suffixes only on defaults, and
// sanitise target strings safely.
func TestSSHProfileIsolationAndSanitisation(t *testing.T) {
	root := t.TempDir()
	dataHome := filepath.Join(root, "xdg-data")
	home := filepath.Join(root, "home")
	nyalaProfile := filepath.Join(root, "ambient-nyala-profile")
	explicitProfile := filepath.Join(root, "explicit-profile")

	t.Setenv("NYALA_PROFILE", nyalaProfile)
	t.Setenv("XDG_DATA_HOME", dataHome)
	setHome(t, home)

	const target = "alice@dev.example.com"
	wantKey := sshProfileKey(target)

	// XDG_DATA_HOME default ignores NYALA_PROFILE.
	e := New("")
	if err := e.SetSSHProfileDir("", target); err != nil {
		t.Fatalf("SetSSHProfileDir(xdg): %v", err)
	}
	wantXDG := filepath.Join(dataHome, "nyala", "ssh", wantKey)
	if e.profileDir != wantXDG {
		t.Errorf("XDG profileDir = %q, want %q", e.profileDir, wantXDG)
	}
	if !e.defaultProfile {
		t.Error("defaultProfile = false for default SSH profile, want true")
	}

	// Fallback to ~/.local/share/nyala/ssh/<key> when XDG_DATA_HOME is empty.
	t.Setenv("XDG_DATA_HOME", "")
	eHome := New("")
	if err := eHome.SetSSHProfileDir("", target); err != nil {
		t.Fatalf("SetSSHProfileDir(home): %v", err)
	}
	wantHome := filepath.Join(home, ".local", "share", "nyala", "ssh", wantKey)
	if eHome.profileDir != wantHome {
		t.Errorf("home profileDir = %q, want %q", eHome.profileDir, wantHome)
	}

	// Explicit --profile overrides host-scoped directory and disables suffixing.
	eExplicit := New("")
	if err := eExplicit.SetSSHProfileDir(explicitProfile, target); err != nil {
		t.Fatalf("SetSSHProfileDir(explicit): %v", err)
	}
	if eExplicit.profileDir != explicitProfile {
		t.Errorf("explicit profileDir = %q, want %q", eExplicit.profileDir, explicitProfile)
	}
	if eExplicit.defaultProfile {
		t.Error("defaultProfile = true for explicit --profile, want false")
	}

	// Browser-family suffixing applies to default SSH profiles, not explicit ones.
	if runtime.GOOS != "windows" {
		for _, tc := range []struct {
			browser string
			suffix  string
		}{
			{"brave-browser", "-brave"},
			{"microsoft-edge", "-edge"},
		} {
			t.Run("family_"+tc.browser, func(t *testing.T) {
				_, binPath := fakeExecutable(t, tc.browser, "")
				t.Setenv("XDG_DATA_HOME", dataHome)

				defEng := New(binPath)
				if err := defEng.SetSSHProfileDir("", target); err != nil {
					t.Fatalf("SetSSHProfileDir: %v", err)
				}
				if _, err := defEng.resolveBrowser(binPath); err != nil {
					t.Fatalf("resolveBrowser: %v", err)
				}
				if want := wantXDG + tc.suffix; defEng.profileDir != want {
					t.Errorf("default %s profileDir = %q, want %q", tc.browser, defEng.profileDir, want)
				}

				expEng := New(binPath)
				if err := expEng.SetSSHProfileDir(explicitProfile, target); err != nil {
					t.Fatalf("SetSSHProfileDir(explicit): %v", err)
				}
				if _, err := expEng.resolveBrowser(binPath); err != nil {
					t.Fatalf("resolveBrowser(explicit): %v", err)
				}
				if expEng.profileDir != explicitProfile {
					t.Errorf("explicit %s profileDir = %q, want %q", tc.browser, expEng.profileDir, explicitProfile)
				}
			})
		}
	}

	// Sanitisation, length cap, case-insensitive collision safety, and fallback.
	longTarget := strings.Repeat("a", 47) + ".long-tail-beyond-48-bytes"
	keyLong := sshProfileKey(longTarget)
	sumLong := sha256.Sum256([]byte(longTarget))
	wantLong := strings.Repeat("a", 47) + "-" + hex.EncodeToString(sumLong[:4])
	if keyLong != wantLong {
		t.Errorf("sshProfileKey(long) = %q, want %q", keyLong, wantLong)
	}

	keyDots := sshProfileKey("....")
	if !strings.HasPrefix(keyDots, "host-") {
		t.Errorf("sshProfileKey(\"....\") = %q, want host-<hash8>", keyDots)
	}

	keyUpper := sshProfileKey("DevBox")
	keyLower := sshProfileKey("devbox")
	if strings.EqualFold(keyUpper, keyLower) {
		t.Errorf("case-only targets collided: %q vs %q", keyUpper, keyLower)
	}

	keySpecial := sshProfileKey("alice@[2001:db8::1]")
	if strings.ContainsAny(keySpecial, `/:*?"<>|\[]`) {
		t.Errorf("sshProfileKey(ipv6) = %q contains unsafe filesystem characters", keySpecial)
	}
}

// TestSSHExclusiveProfileRejectsSharingAndStopsStalePID covers T2: an
// exclusive SSH profile holds LOCK_EX without downgrading, rejects a second
// concurrent session immediately, allows re-entry by the owning guard, and
// stops rather than adopts a stale browser PID bound to an old proxy port.
func TestSSHExclusiveProfileRejectsSharingAndStopsStalePID(t *testing.T) {
	t.Run("rejects_concurrent_session_without_retry", func(t *testing.T) {
		profileDir := filepath.Join(t.TempDir(), "ssh-exclusive")
		if err := os.MkdirAll(profileDir, 0o700); err != nil {
			t.Fatalf("mkdir profile: %v", err)
		}

		// First engine acquires LOCK_EX and keeps it exclusively.
		first := New("")
		if err := first.SetSSHProfileDir(profileDir, "devbox"); err != nil {
			t.Fatalf("first SetSSHProfileDir: %v", err)
		}
		first.SetSSHProxy("127.0.0.1:41001")
		t.Cleanup(func() { _ = first.Close() })

		if err := first.openProfileGuard(); err != nil {
			t.Fatalf("first openProfileGuard: %v", err)
		}
		if won, err := first.profileGuard.tryExclusive(); err != nil || !won {
			t.Fatalf("first tryExclusive = (%v, %v), want (true, nil)", won, err)
		}
		// Re-entering tryExclusive on the owning guard (as sharedCloseOp and
		// crash recovery do) must succeed immediately without dropping the lock.
		if won, err := first.profileGuard.tryExclusive(); err != nil || !won {
			t.Fatalf("owning guard re-entrant tryExclusive = (%v, %v), want (true, nil)", won, err)
		}

		// Second concurrent SSH engine on the same profile fails immediately.
		second := New("")
		if err := second.SetSSHProfileDir(profileDir, "devbox"); err != nil {
			t.Fatalf("second SetSSHProfileDir: %v", err)
		}
		second.SetSSHProxy("127.0.0.1:41002")
		t.Cleanup(func() { _ = second.Close() })

		start := time.Now()
		_, _, _, err := second.launchShared(allocatorConfig{
			execPath:         "chromium",
			profileDir:       profileDir,
			scale:            1,
			exclusiveProfile: true,
		})
		elapsed := time.Since(start)
		if !errors.Is(err, errProfileInUse) {
			t.Fatalf("second launchShared error = %v, want errProfileInUse", err)
		}
		if elapsed > time.Second {
			t.Errorf("second launchShared took %v, want immediate non-retryable failure", elapsed)
		}
		if strings.Contains(err.Error(), "attempts") {
			t.Errorf("second launchShared error = %q, should not wrap retry attempts", err)
		}
		if second.profileGuard.mode != 0 {
			t.Errorf("second guard mode = %d, want 0", second.profileGuard.mode)
		}
		// Closing the rejected engine must not release the first engine's lock.
		if err := second.Close(); err != nil {
			t.Fatalf("second Close: %v", err)
		}
		thirdFD := openLockFD(t, profileDir)
		if flockNB(t, thirdFD, lockShared) {
			t.Error("first engine lost exclusive lock after rejected second engine closed")
		}
	})

	t.Run("keeps_exclusive_lock_and_stops_stale_pid_without_adopting", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("fake browser uses POSIX shell")
		}
		profileDir := filepath.Join(t.TempDir(), "ssh-stale")
		if err := os.MkdirAll(profileDir, 0o700); err != nil {
			t.Fatalf("mkdir profile: %v", err)
		}
		if err := os.WriteFile(devToolsActivePortPath(profileDir), []byte("9444\n/devtools/browser/stale\n"), 0o600); err != nil {
			t.Fatalf("write DevToolsActivePort: %v", err)
		}

		argvFile := filepath.Join(t.TempDir(), "argv")
		t.Setenv("NYALA_TEST_ARGV_FILE", argvFile)
		const freshPort = "9555"
		const freshPath = "/devtools/browser/fresh"
		_, browserPath := fakeExecutable(t, "chromium",
			"printf '%s\\n' \"$@\" > \"$NYALA_TEST_ARGV_FILE\"\n"+
				"printf '"+freshPort+"\\n"+freshPath+"\\n' > \""+devToolsActivePortPath(profileDir)+"\"\n"+
				"sleep 30\n")

		e := New("")
		if err := e.SetSSHProfileDir(profileDir, "devbox"); err != nil {
			t.Fatalf("SetSSHProfileDir: %v", err)
		}
		e.SetSSHProxy("127.0.0.1:42222")
		t.Cleanup(func() { _ = e.Close() })

		cfg := allocatorConfig{
			execPath:             browserPath,
			profileDir:           profileDir,
			scale:                1,
			proxy:                e.proxy,
			disableNonProxiedUDP: e.disableNonProxiedUDP,
			exclusiveProfile:     e.exclusiveProfile,
		}

		if err := e.openProfileGuard(); err != nil {
			t.Fatalf("openProfileGuard: %v", err)
		}
		guard := e.profileGuard
		if won, err := guard.tryExclusive(); err != nil || !won {
			t.Fatalf("tryExclusive = (%v, %v), want (true, nil)", won, err)
		}
		if err := checkProfileBrowser(guard, cfg, true); err != nil {
			t.Fatalf("checkProfileBrowser: %v", err)
		}

		// Spawn a live fake browser owned by this profile and reap it
		// asynchronously so processGone observes its termination immediately.
		executable, err := os.Executable()
		if err != nil {
			t.Fatalf("os.Executable: %v", err)
		}
		staleCmd := exec.CommandContext(context.Background(), executable,
			"--test.run=^TestProfileBrowserOwnerProcess$", "--", "--user-data-dir="+profileDir)
		staleCmd.Args[0] = cfg.execPath
		staleCmd.Env = append(os.Environ(), "NYALA_TEST_PROFILE_OWNER=1")
		staleIn, err := staleCmd.StdinPipe()
		if err != nil {
			t.Fatalf("stale StdinPipe: %v", err)
		}
		staleOut, err := staleCmd.StdoutPipe()
		if err != nil {
			t.Fatalf("stale StdoutPipe: %v", err)
		}
		if err := staleCmd.Start(); err != nil {
			t.Fatalf("start stale owner: %v", err)
		}
		staleDone := make(chan struct{})
		go func() {
			_ = staleCmd.Wait()
			close(staleDone)
		}()
		t.Cleanup(func() {
			_ = staleIn.Close()
			if staleCmd.Process != nil {
				_ = staleCmd.Process.Kill()
			}
			<-staleDone
		})
		if _, err := io.ReadFull(staleOut, make([]byte, 1)); err != nil {
			t.Fatalf("wait for stale owner ready: %v", err)
		}
		stalePID := staleCmd.Process.Pid
		if err := guard.writePID(stalePID); err != nil {
			t.Fatalf("writePID: %v", err)
		}

		var dialedURLs []string
		connect := func(parent context.Context, wsURL string, _ time.Duration) (context.Context, context.CancelFunc, error) {
			dialedURLs = append(dialedURLs, wsURL)
			ctx, cancel := context.WithCancel(parent)
			return ctx, cancel, nil
		}

		_, closeSocket, err := attachShared(guard, cfg, connect)
		if err != nil {
			t.Fatalf("attachShared: %v", err)
		}
		t.Cleanup(func() {
			closeSocket()
			if freshPID, ok := guard.readPID(); ok && freshPID != stalePID {
				stopBrowser(freshPID, profileDir)
			}
		})

		// Stale browser must have been stopped without ever dialling its URL.
		wantFreshURL := "ws://127.0.0.1:" + freshPort + freshPath
		if !slices.Equal(dialedURLs, []string{wantFreshURL}) {
			t.Errorf("dialed URLs = %v, want only fresh browser [%s]", dialedURLs, wantFreshURL)
		}
		if processAlive(stalePID) {
			t.Errorf("stale browser PID %d is still alive; exclusiveProfile must stop it before spawning", stalePID)
		}
		// Exclusive lock must remain LOCK_EX (not downgraded to LOCK_SH).
		if guard.mode != lockExclusive {
			t.Errorf("guard mode after attachShared = %d, want lockExclusive (%d)", guard.mode, lockExclusive)
		}
		otherFD := openLockFD(t, profileDir)
		if flockNB(t, otherFD, lockShared) {
			t.Error("another descriptor acquired LOCK_SH on an exclusive SSH profile")
		}

		rawArgv, err := os.ReadFile(argvFile)
		if err != nil {
			t.Fatalf("read recorded argv: %v", err)
		}
		argv := strings.Split(strings.TrimSpace(string(rawArgv)), "\n")
		for _, want := range []string{
			"--user-data-dir=" + profileDir,
			"--proxy-server=socks5://127.0.0.1:42222",
			"--proxy-bypass-list=<-loopback>",
			"--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
		} {
			if !slices.Contains(argv, want) {
				t.Errorf("freshly spawned argv %v missing %q", argv, want)
			}
		}
	})
}
