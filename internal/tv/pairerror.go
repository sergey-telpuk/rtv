package tv

import (
	"errors"
	"fmt"
	"strings"
)

// ErrEncryptedTV is returned for 2014–2015 (H/J series) Samsung TVs.
var ErrEncryptedTV = errors.New("This looks like a 2014–2015 Samsung TV (H or J series). Those models use encrypted PIN pairing, which RTV Remote does not support. TVs from 2016 on and from 2013 and older work.")

// PairError explains why the TV did not accept the remote, with the verbatim attempts behind it.
type PairError struct {
	// Kind is the Outcome* value that best explains the failure.
	Kind     string
	Attempts []RemoteAttempt
}

// kindPriority ranks outcomes: what the TV actually said beats connection trouble.
var kindPriority = []string{
	OutcomeUnauthorized, OutcomeTimeout, OutcomeSilent, OutcomeTLS, OutcomeRejected,
	OutcomeError, OutcomeClosed, OutcomeRefused, OutcomeUnreachable,
}

func newPairError(attempts []RemoteAttempt) *PairError {
	best := len(kindPriority)
	for _, a := range attempts {
		for i, k := range kindPriority {
			if a.Outcome == k && i < best {
				best = i
			}
		}
	}
	kind := OutcomeError
	if best < len(kindPriority) {
		kind = kindPriority[best]
	}
	return &PairError{Kind: kind, Attempts: attempts}
}

func (e *PairError) attemptWith(kind string) RemoteAttempt {
	for _, a := range e.Attempts {
		if a.Outcome == kind {
			return a
		}
	}
	return RemoteAttempt{}
}

func (e *PairError) Error() string {
	a := e.attemptWith(e.Kind)
	switch e.Kind {
	case OutcomeUnauthorized:
		return "The TV rejected RTV Remote without showing the Allow prompt. On the TV open Settings › General › External Device Manager › Device Connection Manager: set Access Notification to First time only, then open Device List and remove RTV Remote (or set it to Allow). Then tap Try again."
	case OutcomeTimeout:
		return "The TV waited for an answer and gave up. Keep the TV switched on (not in standby), watch for the Allow prompt and choose Allow with the TV's own remote within 30 seconds. If no prompt appeared at all, check Device Connection Manager › Access Notification and make sure RTV Remote is not Denied in the Device List. Then tap Try again."
	case OutcomeSilent:
		return "The TV accepted the connection but never answered, and no Allow prompt was reported. Switch the TV fully on (not standby) and check Settings › General › External Device Manager › Device Connection Manager: Access Notification must be First time only and RTV Remote must not be Denied in the Device List. Then tap Try again, or open Diagnostics and send the screenshot."
	case OutcomeTLS:
		return fmt.Sprintf("The TV's secure remote port (8002) refused the TLS handshake (%s), and the plain port 8001 did not work either. Open Diagnostics and send the screenshot.", a.Detail)
	case OutcomeRejected:
		return fmt.Sprintf("The TV answered the remote-control request with an HTTP error (%s). This model may not support this remote protocol. Open Diagnostics and send the screenshot.", a.Detail)
	case OutcomeClosed:
		return fmt.Sprintf("The TV closed the connection without an answer (%s). Turn the TV fully on and try again; if it keeps happening, open Diagnostics and send the screenshot.", strings.TrimPrefix(a.Detail, "the TV closed the connection: "))
	case OutcomeRefused, OutcomeUnreachable:
		return "Cannot open the TV's remote-control ports 8001 and 8002 (closed or unreachable). Switch the TV fully on (not standby), keep the phone on the same Wi-Fi as the TV (no guest network or client isolation), and in the TV's Settings › General › Network › Expert Settings turn on Power On with Mobile / IP Remote. TVs from 2014–2015 (H/J series) are not supported. Open Diagnostics to see which ports answer."
	}
	if a.Detail != "" {
		return "The TV did not accept the connection: " + a.Detail
	}
	return "The TV did not accept the connection."
}
