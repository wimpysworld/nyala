package engine

import (
	"time"
)

// snapshotReadTimeout bounds one in-page text-walk read. Document layout can
// wedge, and the snapshot goroutine is the only one that decodes text, so a hung
// read must not block session teardown. It matches fontCalibrationTimeout,
// the other bounded layout read on this goroutine.
const snapshotReadTimeout = 2 * time.Second

// hiddenOpacityEps is the effective-opacity floor below which a text run is treated
// as invisible and dropped. A visibility:hidden or opacity:0 element still lays out
// a box, so its text would compose phantom runs over the page without this drop. The
// in-page walk folds the effective-opacity check into the tree walk against this
// floor, so a hidden node emits no run.
const hiddenOpacityEps = 0.05

// opaqueCoverAlpha is the composited background alpha floor (0..255) at which a
// covering element is treated as opaque by the in-page occlusion cull and fixed-box
// coverage flag. At 224 (about 88% opacity) it sits below 0.9 * 255 = 230, so
// near-opaque banners and modals (such as rgba(0, 0, 0, 0.9)) cull underlying text,
// while staying above 0.85 * 255 = 217 and translucent scrims (0.3 * 255 = 77), so
// reader-visible text behind semi-transparent overlays survives.
const opaqueCoverAlpha = 224
