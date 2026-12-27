package monitor

import (
	"context"
	"crypto/rand"
	"fmt"
	"sync"
	"time"
)

const (
	tickInterval = time.Second
	senderGrace  = 5 * time.Second
)

// Daemon runs the monitors in the store. It runs one-shot and repeat commands
// when they are due, keeps stream commands running, and hands every alert to the
// sender. Changes the CLI makes (pause, resume, rm) reach it through the store on
// its next tick.
type Daemon struct {
	store   *Store
	sender  *Sender
	log     *Logger
	tick    time.Duration
	wg      sync.WaitGroup
	mu      sync.Mutex
	polls   map[string]bool
	streams map[string]*Stream
}

// NewDaemon returns a daemon that delivers alerts through dest.
func NewDaemon(store *Store, dest Deliverer, log *Logger) *Daemon {
	d := &Daemon{
		store: store, log: log, tick: tickInterval,
		polls: map[string]bool{}, streams: map[string]*Stream{},
	}
	d.sender = NewSender(dest, func() (string, error) { return EnsureDedicatedChat(store) }, log, DefaultBackoff)
	return d
}

// Run serves monitors until ctx ends, then stops them and drains the outbox.
func (d *Daemon) Run(ctx context.Context) error {
	sctx, cancelSender := context.WithCancel(context.Background())
	defer cancelSender()
	go d.sender.Run(sctx)
	if err := d.recover(); err != nil {
		return err
	}
	d.log.Printf("daemon started")
	t := time.NewTicker(d.tick)
	defer t.Stop()
	for {
		d.reconcile(ctx)
		select {
		case <-ctx.Done():
			d.shutdown(cancelSender)
			d.log.Printf("daemon stopped")
			return nil
		case <-t.C:
		}
	}
}

// recover marks streams that were running when the daemon last stopped without
// a clean shutdown. Their command cannot be resumed, so the chat is told.
func (d *Daemon) recover() error {
	var lost []Spec
	err := d.store.Update(func(st *State) error {
		for _, m := range st.Monitors {
			if m.Mode == ModeStream && m.Running {
				m.Running = false
				m.Status = StatusInterrupted
				m.Note = "the daemon was not running"
				lost = append(lost, *m)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, m := range lost {
		d.sender.Enqueue(m.Name, m.Chat, Compose(m.Name,
			"interrupted: the daemon was not running when the command last ran. Resume it with muse monitor resume "+m.Name+".", ""))
	}
	return nil
}

func (d *Daemon) reconcile(ctx context.Context) {
	st, err := d.store.Read()
	if err != nil {
		d.log.Printf("could not read monitor state: %v", err)
		return
	}
	now := time.Now()
	known := map[string]bool{}
	for _, m := range st.Monitors {
		known[m.ID] = true
		snap := *m
		if m.Mode == ModeStream {
			if m.Status == StatusActive {
				d.startStream(snap)
			} else {
				d.stopStream(m.ID, endPaused)
			}
			continue
		}
		if m.Status == StatusActive && (!m.NextRunAt.After(now) || !m.ExpiresAt.After(now)) {
			d.startPoll(ctx, snap)
		}
	}
	d.mu.Lock()
	var removed []string
	for id := range d.streams {
		if !known[id] {
			removed = append(removed, id)
		}
	}
	d.mu.Unlock()
	for _, id := range removed {
		d.stopStream(id, endRemoved)
	}
}

func (d *Daemon) startPoll(ctx context.Context, snap Spec) {
	d.mu.Lock()
	if d.polls[snap.ID] {
		d.mu.Unlock()
		return
	}
	d.polls[snap.ID] = true
	d.wg.Add(1)
	d.mu.Unlock()
	go d.pollRun(ctx, snap)
}

// pollRun runs a one-shot or repeat command once and records the result. A run
// that was cut short by shutdown is not recorded, so it is due again on restart.
func (d *Daemon) pollRun(ctx context.Context, snap Spec) {
	defer d.wg.Done()
	defer func() {
		d.mu.Lock()
		delete(d.polls, snap.ID)
		d.mu.Unlock()
	}()
	res := RunOnce(ctx, snap.When, snap.Cwd)
	if ctx.Err() != nil {
		return
	}
	now := time.Now()
	var alert string
	err := d.store.Update(func(st *State) error {
		m := st.byID(snap.ID)
		if m == nil || m.Status != StatusActive {
			return nil
		}
		matched := res.StartErr == nil && !res.TimedOut && res.Exit == 0
		m.Runs++
		m.LastRunAt = now
		m.LastExit = res.Exit
		switch m.Mode {
		case ModePoll:
			if matched {
				m.Status = StatusDone
				alert = Compose(m.Name, m.Message, res.Stdout)
				return nil
			}
		case ModeRepeat:
			if matched && !m.LastMatch {
				alert = Compose(m.Name, m.Message, res.Stdout)
			}
			m.LastMatch = matched
		}
		if !now.Before(m.ExpiresAt) {
			m.Status = StatusExpired
			m.Note = "expired"
			if alert == "" {
				alert = Compose(m.Name, "expired after "+humanTTL(m.TTLSec)+" with no match.", "")
			}
			return nil
		}
		m.NextRunAt = now.Add(m.Every())
		return nil
	})
	if err != nil {
		d.log.Printf("%s: could not record the run: %v", snap.Name, err)
	}
	d.logRun(snap, res)
	if alert != "" {
		d.sender.Enqueue(snap.Name, snap.Chat, alert)
	}
}

func (d *Daemon) logRun(snap Spec, res PollResult) {
	switch {
	case res.StartErr != nil:
		d.log.Printf("%s: the command could not start: %v", snap.Name, res.StartErr)
	case res.TimedOut:
		d.log.Printf("%s: the command timed out after %s", snap.Name, pollTimeout)
	case res.Exit == 127:
		d.log.Printf("%s: exit 127, the command was not found", snap.Name)
	default:
		d.log.Printf("%s: ran, exit %d", snap.Name, res.Exit)
	}
}

// startStream starts a stream monitor's command unless it is already running.
// d.mu is held across StartStream so a command that exits at once cannot reach
// its end handler before the stream is recorded.
func (d *Daemon) startStream(snap Spec) {
	d.mu.Lock()
	defer d.mu.Unlock()
	id := snap.ID
	if _, running := d.streams[id]; running {
		return
	}
	if err := d.store.Update(func(st *State) error {
		if m := st.byID(id); m != nil {
			m.Running = true
		}
		return nil
	}); err != nil {
		d.log.Printf("%s: could not record the stream start: %v", snap.Name, err)
		return
	}
	emit := func(evidence string) {
		d.sender.Enqueue(snap.Name, snap.Chat, Compose(snap.Name, snap.Message, evidence))
	}
	end := func(reason endReason, exit int, evidence string) {
		d.mu.Lock()
		delete(d.streams, id)
		d.mu.Unlock()
		d.endStream(snap, reason, exit, evidence)
		d.wg.Done()
	}
	d.wg.Add(1)
	s, err := StartStream(&snap, snap.Cwd, emit, end, d.log)
	if err != nil {
		d.wg.Done()
		d.log.Printf("%s: the stream could not start: %v", snap.Name, err)
		if uerr := d.store.Update(func(st *State) error {
			if m := st.byID(id); m != nil {
				m.Running = false
				m.Status = StatusStopped
				m.Note = "could not start"
			}
			return nil
		}); uerr != nil {
			d.log.Printf("%s: could not record the failed start: %v", snap.Name, uerr)
		}
		d.sender.Enqueue(snap.Name, snap.Chat, Compose(snap.Name, "could not start: "+err.Error(), ""))
		return
	}
	d.streams[id] = s
}

func (d *Daemon) stopStream(id string, reason endReason) {
	d.mu.Lock()
	s := d.streams[id]
	d.mu.Unlock()
	if s != nil {
		s.Stop(reason)
	}
}

// endStream records how a stream stopped and queues the exit alert when the chat
// should hear about it. A pause or a removal is not an exit, so it posts nothing.
func (d *Daemon) endStream(snap Spec, reason endReason, exit int, evidence string) {
	var status, note, notice string
	switch reason {
	case endExited:
		status, note = StatusDone, fmt.Sprintf("exited with code %d", exit)
		notice = fmt.Sprintf("ended with exit code %d.", exit)
	case endExpired:
		status, note = StatusExpired, "expired"
		notice = "expired after " + humanTTL(snap.TTLSec) + "."
	case endRateLimited:
		status, note = StatusStopped, "more than 5 alerts in a minute"
		notice = "stopped: more than 5 alerts in a minute. Tighten the --match filter."
	case endShutdown:
		status, note = StatusInterrupted, "the daemon stopped while it ran"
		notice = "interrupted: the daemon stopped while the command ran. Resume it with muse monitor resume " + snap.Name + "."
	}
	if err := d.store.Update(func(st *State) error {
		m := st.byID(snap.ID)
		if m == nil {
			return nil
		}
		m.Running = false
		if status != "" {
			m.Status, m.Note = status, note
		}
		return nil
	}); err != nil {
		d.log.Printf("%s: could not record the stream end: %v", snap.Name, err)
	}
	d.log.Printf("%s: stream ended", snap.Name)
	if notice != "" {
		d.sender.Enqueue(snap.Name, snap.Chat, Compose(snap.Name, notice, evidence))
	}
}

func (d *Daemon) shutdown(cancelSender context.CancelFunc) {
	d.mu.Lock()
	for _, s := range d.streams {
		s.Stop(endShutdown)
	}
	d.mu.Unlock()
	done := make(chan struct{})
	go func() {
		d.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(stopGrace + 2*time.Second):
		d.log.Printf("some monitors did not stop in time")
	}
	if !d.sender.Close(senderGrace) {
		d.log.Printf("alerts were still queued at shutdown and were dropped")
	}
	cancelSender()
}

// EnsureDedicatedChat returns the side chat monitors post to, minting its id on
// first use. Minting the id does not contact Muse. The chat appears in Muse when
// the first alert lands in it.
func EnsureDedicatedChat(store *Store) (string, error) {
	var id string
	err := store.Update(func(st *State) error {
		if st.DedicatedChat == "" {
			u, err := newUUID()
			if err != nil {
				return err
			}
			st.DedicatedChat = u
		}
		id = st.DedicatedChat
		return nil
	})
	return id, err
}

func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

func humanTTL(sec int64) string {
	if sec > 0 && sec%86400 == 0 {
		if sec == 86400 {
			return "1 day"
		}
		return fmt.Sprintf("%d days", sec/86400)
	}
	return (time.Duration(sec) * time.Second).String()
}

func (st *State) byID(id string) *Spec {
	for _, m := range st.Monitors {
		if m.ID == id {
			return m
		}
	}
	return nil
}
