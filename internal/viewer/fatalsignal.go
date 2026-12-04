package viewer

import (
	"os"
	"os/signal"
)

// NotifyFatalSignals registers a buffered channel for the viewer's terminating
// signals (SIGHUP, SIGINT, SIGQUIT, and SIGTERM). Callers that start resources
// such as an SSH tunnel before entering the viewer can register once before
// startup and pass the channel to StreamWithFatalSignals so no gap reverts the
// signal disposition to default.
func NotifyFatalSignals() chan os.Signal {
	fatal := make(chan os.Signal, 1)
	signal.Notify(fatal, fatalSignals...)
	return fatal
}

// pollFatalSignal returns a queued fatal signal without blocking.
func pollFatalSignal(fatal <-chan os.Signal) (os.Signal, bool) {
	select {
	case sig, ok := <-fatal:
		return sig, ok
	default:
		return nil, false
	}
}

// watchFatalSignal takes ownership of a channel registered with signal.Notify.
// Its stop function lets the watcher finish any received or queued signal
// before the caller can return normally.
func watchFatalSignal(fatal chan os.Signal, restore func(), closeEngine func() error, exit func(int)) func() {
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		if sig, ok := <-fatal; ok {
			handleFatalSignal(sig, restore, closeEngine, exit)
		}
	}()
	return func() {
		signal.Stop(fatal)
		close(fatal)
		<-finished
	}
}
