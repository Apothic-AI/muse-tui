package wizard

// Session is the route plus its document plus the store: the three things a key
// handler needs, and the only object .65 should have to hold.
//
// Every transition saves before it returns, so a kill between any two keys -
// including Ctrl+C, which .65 routes through Save - leaves a document that
// resumes at the step the person was looking at.
//
// It probes nothing. Facts comes from the caller, which is what keeps the route
// testable without a gadget and keeps the real probes in .57/.60.

import "time"

// Session is the wizard's live state.
type Session struct {
	store Store

	doc Document
}

// Open reads the saved document from store and re-verifies it against facts.
//
// If there is nothing usable - missing, corrupt, newer - the session starts at
// readiness carrying the store's sentence, because a wizard must always say why
// it is starting over rather than silently look new.
func Open(store Store, facts Facts) (Session, Outcome, error) {
	load, err := store.Read()
	if err != nil {
		return Session{}, Outcome{}, err
	}
	s := Session{store: store, doc: load.Doc}
	doc, expectation := s.doc.Resume(facts)

	out := Outcome{Doc: doc, Step: expectation.Step}
	if expectation.Issue != nil {
		out.Sentence = expectation.Issue.Sentence
	}
	if load.Sentence != "" {
		out.Sentence = joinSentence(load.Sentence, out.Sentence)
	}
	s.doc = doc
	return s, out, nil
}

// joinSentence joins two sentences with a full stop so neither is lost.
func joinSentence(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + ". " + b
}

// Doc returns the current document.
func (s Session) Doc() Document { return s.doc }

// Step returns the step the wizard is on.
func (s Session) Step() StepID { return s.doc.Step }

// Advance applies an action, saves, and returns what it did.
//
// A save failure is returned, not swallowed: a wizard that could not record
// progress must say so while the person is still looking at it.
func (s *Session) Advance(f Facts, a Action, now time.Time) (Outcome, error) {
	out := Advance(s.doc, f, a, now)
	s.doc = out.Doc
	if err := s.store.Save(s.doc); err != nil {
		return out, err
	}
	return out, nil
}

// Record marks the current step done with the evidence it earned, and saves.
// A step calls this once it has something true to show; Advance(ActNext) then.
// re-reads that evidence through Trusted, so "next" can never outrun a record.
func (s *Session) Record(ev StepEvidence, at time.Time) error {
	if s.doc.Evidence == nil {
		s.doc.Evidence = Evidence{}
	}
	s.doc.Evidence[s.doc.Step] = ev
	s.doc.Complete(s.doc.Step, at)
	return s.store.Save(s.doc)
}

// Save records the current document. Ctrl+C calls this before quitting.
func (s *Session) Save() error { return s.store.Save(s.doc) }
