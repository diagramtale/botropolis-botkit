// The calls the bot made on each person's app and has not yet had
// answered, so a Session cancels only its own person's.

package botkit

import "sync"

// mostOpenCalls is the most unanswered calls kept per person; past it the
// oldest is forgotten, and can no longer be cancelled. It is also the
// most results kept per person that came before their call was recorded.
const mostOpenCalls int = 64

// openCall is one unanswered call: its request ID, and whether a Cancel
// of it is under way.
type openCall struct {
	request    string
	cancelling bool
}

// callBook is each person's unanswered calls, oldest first, and the
// results that came before their call was recorded. It is kept in memory
// only: after a restart it holds no call.
type callBook struct {
	lock sync.Mutex
	open map[string][]openCall
	// early are requests whose result came before made recorded them,
	// by person, so made does not record them as unanswered.
	early map[string][]string
}

// newCallBook is a book with no calls in it.
func newCallBook() *callBook {
	return &callBook{open: map[string][]openCall{}, early: map[string][]string{}}
}

// made records request, a call made on account's app, unless its result
// has already come.
func (book *callBook) made(account string, request string) {
	book.lock.Lock()
	defer book.lock.Unlock()
	var came []string = book.early[account]
	var place int = indexOf(came, request)
	if place >= 0 {
		book.early[account] = append(came[:place:place], came[place+1:]...)
		if len(book.early[account]) == 0 {
			delete(book.early, account)
		}
		return
	}
	var calls []openCall = append(book.open[account], openCall{request: request})
	if len(calls) > mostOpenCalls {
		calls = calls[len(calls)-mostOpenCalls:]
	}
	book.open[account] = calls
}

// claim marks request, an unanswered call made on account's app, as
// being cancelled, in one step, so only one Cancel of it reaches the
// CLI; false if it is not one, or is already being cancelled.
func (book *callBook) claim(account string, request string) bool {
	book.lock.Lock()
	defer book.lock.Unlock()
	var place int = book.find(account, request)
	if place < 0 || book.open[account][place].cancelling {
		return false
	}
	book.open[account][place].cancelling = true
	return true
}

// release ends a claim whose cancel failed: request may be cancelled
// again, unless it was answered or forgotten meanwhile.
func (book *callBook) release(account string, request string) {
	book.lock.Lock()
	defer book.lock.Unlock()
	var place int = book.find(account, request)
	if place >= 0 {
		book.open[account][place].cancelling = false
	}
}

// holds is whether request is an unanswered call made on account's app.
func (book *callBook) holds(account string, request string) bool {
	book.lock.Lock()
	defer book.lock.Unlock()
	return book.find(account, request) >= 0
}

// ended drops request, answered, from account's calls; a result for a
// request not yet recorded is kept, so made does not record it.
func (book *callBook) ended(account string, request string) {
	book.lock.Lock()
	defer book.lock.Unlock()
	if book.drop(account, request) {
		return
	}
	var came []string = append(book.early[account], request)
	if len(came) > mostOpenCalls {
		came = came[len(came)-mostOpenCalls:]
	}
	book.early[account] = came
}

// cancelled drops request, cancelled, from account's calls.
func (book *callBook) cancelled(account string, request string) {
	book.lock.Lock()
	defer book.lock.Unlock()
	book.drop(account, request)
}

// drop takes request out of account's calls, false if it was not there;
// the lock is held.
func (book *callBook) drop(account string, request string) bool {
	var place int = book.find(account, request)
	if place < 0 {
		return false
	}
	var calls []openCall = book.open[account]
	calls = append(calls[:place:place], calls[place+1:]...)
	if len(calls) == 0 {
		delete(book.open, account)
		return true
	}
	book.open[account] = calls
	return true
}

// forget drops every call of account's, as they removed the bot.
func (book *callBook) forget(account string) {
	book.lock.Lock()
	defer book.lock.Unlock()
	delete(book.open, account)
	delete(book.early, account)
}

// find is where request is among account's calls, -1 if not; the lock
// is held.
func (book *callBook) find(account string, request string) int {
	var place int
	var each openCall
	for place, each = range book.open[account] {
		if each.request == request {
			return place
		}
	}
	return -1
}

// indexOf is where request is in requests, -1 if not.
func indexOf(requests []string, request string) int {
	var place int
	var each string
	for place, each = range requests {
		if each == request {
			return place
		}
	}
	return -1
}
