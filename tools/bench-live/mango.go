package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

type mangoClient struct {
	ID           int    `json:"id"`
	AppID        string `json:"appid"`
	AltAppID     string `json:"app_id"`
	Title        string `json:"title"`
	Monitor      string `json:"monitor"`
	IsFloating   bool   `json:"is_floating"`
	IsFullscreen bool   `json:"is_fullscreen"`
	IsOverlay    bool   `json:"is_overlay"`
	X            int    `json:"x"`
	Y            int    `json:"y"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
}

func (c mangoClient) effectiveAppID() string {
	if c.AppID != "" {
		return c.AppID
	}
	return c.AltAppID
}

type mangoMonitor struct {
	Name   string `json:"name"`
	Active bool   `json:"active"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// computeMangoPlacement determines the target coordinates and required MangoWM
// dispatches to bypass Mango's floating-window 90% work-area clamp (which clips
// 2560x1440 and 3440x1440 windows on a 3440x1440 display with a top bar).
func computeMangoPlacement(c mangoClient, mon mangoMonitor, res resolution) (targetX, targetY int, needFloat, needOverlay, needResize bool) {
	targetX = mon.X
	targetY = mon.Y
	if mon.Width > res.W {
		targetX = mon.X + (mon.Width-res.W)/2
	}
	if mon.Height > res.H {
		targetY = mon.Y + (mon.Height-res.H)/2
	}
	needFloat = !c.IsFloating
	spansBar := mon.Height > 0 && res.H >= mon.Height-80
	needOverlay = spansBar && !c.IsOverlay
	needResize = needFloat ||
		c.Width != res.W ||
		c.Height != res.H ||
		(spansBar && (c.X != targetX || c.Y != targetY))
	return targetX, targetY, needFloat, needOverlay, needResize
}

// enforceMangoGeometry watches MangoWM for the newly spawned benchmark window
// and applies exact pixel geometry via mmsg dispatch whenever Mango's
// client_set_floating clamp shrunk or shifted it.
func enforceMangoGeometry(ctx context.Context, appID string, res resolution, procDone <-chan struct{}) {
	if runtime.GOOS != "linux" || strings.TrimSpace(os.Getenv("MANGO_INSTANCE_SIGNATURE")) == "" {
		return
	}
	mmsgPath, err := exec.LookPath("mmsg")
	if err != nil {
		return
	}

	findDeadline := time.Now().Add(5 * time.Second)
	var matched mangoClient
	found := false
	for time.Now().Before(findDeadline) {
		select {
		case <-ctx.Done():
			return
		case <-procDone:
			return
		default:
		}
		if c, ok := findMangoClient(ctx, mmsgPath, appID); ok {
			matched = c
			found = true
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-procDone:
			return
		case <-time.After(40 * time.Millisecond):
		}
	}
	if !found || matched.ID <= 0 {
		return
	}

	mon := findMangoMonitor(ctx, mmsgPath, matched.Monitor)
	apply := func(c mangoClient) bool {
		tx, ty, needFloat, needOverlay, needResize := computeMangoPlacement(c, mon, res)
		if !needFloat && !needOverlay && !needResize {
			return false
		}
		target := fmt.Sprintf("client,%d", c.ID)
		if needFloat {
			runMangoDispatch(ctx, mmsgPath, "togglefloating", target)
		}
		if needOverlay {
			runMangoDispatch(ctx, mmsgPath, "toggleoverlay", target)
		}
		if needResize {
			runMangoDispatch(ctx, mmsgPath, fmt.Sprintf("movewin,%d,%d", tx, ty), target)
			runMangoDispatch(ctx, mmsgPath, fmt.Sprintf("resizewin,%d,%d", res.W, res.H), target)
		}
		return true
	}

	if !apply(matched) {
		return
	}

	// Re-check briefly in case a late Wayland configure reset the geometry.
	for range 5 {
		select {
		case <-ctx.Done():
			return
		case <-procDone:
			return
		case <-time.After(80 * time.Millisecond):
		}
		c, ok := findMangoClientByID(ctx, mmsgPath, matched.ID)
		if !ok {
			return
		}
		apply(c)
	}
}

func runMangoDispatch(ctx context.Context, mmsgPath, action, clientArg string) {
	tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	//nolint:gosec // mmsgPath is resolved via exec.LookPath("mmsg")
	out, err := exec.CommandContext(tctx, mmsgPath, "dispatch", action, clientArg).CombinedOutput()
	if err == nil || ctx.Err() != nil {
		return
	}
	if msg := strings.TrimSpace(string(out)); msg != "" {
		fmt.Fprintf(os.Stderr, "  WARNING: mmsg dispatch %s %s failed: %v (%s)\n", action, clientArg, err, msg)
		return
	}
	fmt.Fprintf(os.Stderr, "  WARNING: mmsg dispatch %s %s failed: %v\n", action, clientArg, err)
}

func listMangoClients(ctx context.Context, mmsgPath string) []mangoClient {
	tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	//nolint:gosec // mmsgPath is resolved via exec.LookPath("mmsg")
	out, err := exec.CommandContext(tctx, mmsgPath, "get", "all-clients").Output()
	if err != nil {
		return nil
	}
	var payload struct {
		Clients []mangoClient `json:"clients"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return nil
	}
	return payload.Clients
}

func findMangoClient(ctx context.Context, mmsgPath, appID string) (mangoClient, bool) {
	for _, c := range listMangoClients(ctx, mmsgPath) {
		if c.effectiveAppID() == appID || c.Title == appID {
			return c, true
		}
	}
	return mangoClient{}, false
}

func findMangoClientByID(ctx context.Context, mmsgPath string, id int) (mangoClient, bool) {
	for _, c := range listMangoClients(ctx, mmsgPath) {
		if c.ID == id {
			return c, true
		}
	}
	return mangoClient{}, false
}

func findMangoMonitor(ctx context.Context, mmsgPath, name string) mangoMonitor {
	tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	//nolint:gosec // mmsgPath is resolved via exec.LookPath("mmsg")
	out, err := exec.CommandContext(tctx, mmsgPath, "get", "all-monitors").Output()
	if err != nil {
		return mangoMonitor{}
	}
	var payload struct {
		Monitors []mangoMonitor `json:"monitors"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return mangoMonitor{}
	}
	var active mangoMonitor
	for _, m := range payload.Monitors {
		if name != "" && m.Name == name {
			return m
		}
		if m.Active {
			active = m
		}
	}
	return active
}

func queryMangoClientDiag(wantAppID string) string {
	mmsgPath, err := exec.LookPath("mmsg")
	if err != nil {
		return ""
	}
	clients := listMangoClients(context.Background(), mmsgPath)
	if len(clients) == 0 {
		return ""
	}
	for _, c := range clients {
		if c.effectiveAppID() == wantAppID || c.Title == wantAppID {
			return fmt.Sprintf("mango client id=%d appid=%q title=%q is_floating=%t is_overlay=%t pos=%d,%d size=%dx%d",
				c.ID, c.effectiveAppID(), c.Title, c.IsFloating, c.IsOverlay, c.X, c.Y, c.Width, c.Height)
		}
	}
	var seen []string
	for _, c := range clients {
		if id := c.effectiveAppID(); id != "" {
			seen = append(seen, id)
		}
	}
	return fmt.Sprintf("no mango client had appid=%q (visible appids: %s)", wantAppID, strings.Join(seen, ", "))
}
