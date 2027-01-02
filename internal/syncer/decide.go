package syncer

// start is what the user saw at the account as they turned the sync on. It
// stands until a first list is agreed on, and says what may be taken in and
// sent until then: what is there later may be another list altogether.
type start struct {
	Cloud      CloudState `json:"cloud"`
	ETag       string     `json:"etag,omitempty"`
	Generation string     `json:"generation,omitempty"`
}

// verdict is what a read of the account calls for.
type verdict int

const (
	nothing  verdict = iota // there is nothing to send and nothing to take in
	toUpload                // what is here is to be sent, as Next sees to
	toResend                // the pending upload is to be made again
	toMerge                 // the account's list is to be put together with this one
	taken                   // the pending upload was taken
	deleted                 // the account's list was deleted
	stopped                 // the user is to look, for the reason given
)

// decide is what the account's answer means for a sync that is on. fresh is
// that the lists here are a new install's, and body the list read.
func decide(s state, fresh bool, cloud CloudState, body, etag, gen string) (verdict, Why) {
	sent := cloud == Present && s.Send != nil && body == s.Send.Body
	if s.Start == nil {
		switch {
		case cloud == Never:
			return stopped, Missing
		case cloud == Gone:
			return deleted, ""
		case gen != s.Generation:
			return stopped, Reopened
		case sent:
			return taken, ""
		}
		return toMerge, ""
	}
	switch s.Start.Cloud {
	case Never:
		switch {
		case cloud == Gone:
			return deleted, ""
		case cloud == Never && s.Send != nil:
			return toResend, ""
		case cloud == Never && fresh:
			return nothing, ""
		case cloud == Never:
			return toUpload, ""
		case sent:
			return taken, ""
		case s.Send == nil && fresh:
			return toMerge, ""
		}
	case Gone:
		switch {
		case cloud == Never:
			return stopped, Missing
		// Deleted again since: making it anew is to be asked again.
		case cloud == Gone && (etag != s.Start.ETag || gen != s.Start.Generation):
			return deleted, ""
		case cloud == Gone && s.Send != nil:
			return toResend, ""
		case cloud == Gone:
			return toUpload, ""
		case sent && gen != s.Start.Generation:
			return taken, ""
		}
	case Present:
		switch {
		case cloud == Never:
			return stopped, Missing
		case cloud == Gone:
			return deleted, ""
		case gen != s.Start.Generation:
			return stopped, Reopened
		}
		return toMerge, ""
	}
	return stopped, Changed
}

// condition is the version an upload is to replace, "" for none yet. There is no
// sending at all until what was seen at the account has been taken in.
func (s state) condition() (match string, may bool) {
	switch {
	case s.Start == nil:
		return s.ETag, true
	case s.Start.Cloud == Present:
		return "", false
	}
	return s.Start.ETag, true
}
