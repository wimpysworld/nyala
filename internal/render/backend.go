package render

import "fmt"

// Backend identifies one supported terminal rendering backend.
type Backend uint8

const (
	// BackendBlock renders the captured image and text overlay as terminal cells.
	BackendBlock Backend = iota
	// BackendSixel renders the captured image through the Sixel protocol.
	BackendSixel
	// BackendKitty renders the captured image through the Kitty graphics protocol.
	BackendKitty
	// BackendITerm2 renders the captured image through the iTerm2 inline-image protocol.
	BackendITerm2
)

// CaptureFormat identifies the image encoding requested from the browser.
type CaptureFormat uint8

const (
	// CaptureJPEG requests JPEG screencast frames.
	CaptureJPEG CaptureFormat = iota
	// CapturePNG requests PNG screencast frames.
	CapturePNG
)

// ParseBackend parses one backend name at an input boundary.
func ParseBackend(name string) (Backend, error) {
	switch name {
	case BackendBlock.String():
		return BackendBlock, nil
	case BackendSixel.String():
		return BackendSixel, nil
	case BackendKitty.String():
		return BackendKitty, nil
	case BackendITerm2.String():
		return BackendITerm2, nil
	default:
		return BackendBlock, fmt.Errorf("render: unknown backend %q", name)
	}
}

// String returns the stable backend name.
func (b Backend) String() string {
	switch b {
	case BackendSixel:
		return "sixel"
	case BackendKitty:
		return "kitty"
	case BackendITerm2:
		return "iterm2"
	default:
		return "block"
	}
}

// CaptureFormat returns the default browser screencast encoding for the
// backend. Block and Sixel decode every frame, so they capture JPEG; iTerm2
// captures JPEG by default (its PNG fallback overrides to PNG at the engine
// seam); Kitty captures PNG for its direct pass-through (its shm transport
// overrides to JPEG at the engine seam).
func (b Backend) CaptureFormat() CaptureFormat {
	switch b {
	case BackendKitty:
		return CapturePNG
	default:
		return CaptureJPEG
	}
}

func (b Backend) isGraphics() bool {
	return b == BackendSixel || b == BackendKitty || b == BackendITerm2
}

// UsesTextOverlay reports whether the backend consumes the DOM text overlay.
func (b Backend) UsesTextOverlay() bool {
	return !b.isGraphics()
}

// UsesDirectPayload reports whether encoded screencast data can bypass decoding.
func (b Backend) UsesDirectPayload() bool {
	return b == BackendKitty || b == BackendITerm2
}

// UsesLayoutScaling reports whether the backend applies the block layout scale.
func (b Backend) UsesLayoutScaling() bool {
	return !b.isGraphics()
}

// QuantisesScroll reports whether vertical scrolling snaps to whole cells.
func (b Backend) QuantisesScroll() bool {
	return !b.isGraphics()
}
