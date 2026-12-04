// The calls the bot made on each person's app and has not yet had
// answered, so a Session cancels only its own person's.

package botkit

import "sync"

// mostOpenCalls is the most unanswered calls kept per person; past it the
// oldest is forgotten, and can no longer be cancelled.
const mostOpenCalls int = 64

// callBook is each person's unanswered calls, by request ID, oldest
// first.
type callBook struct {
	lock sync.Mutex
	open map[string][]string
}

// newCallBook is a book with no calls in it.
func newCallBook() *callBook {
	return &callBook{open: map[string][]string{}}
}

// made records request, a call made on account's app.
func (book *callBook) made(account string, request string) {
	book.lock.Lock()
	defer book.lock.Unlock()
	var requests []string = append(book.open[account], request)
	if len(requests) > mostOpenCalls {
		requests = requests[len(requests)-mostOpenCalls:]
	}
	book.open[account] = requests
}

// holds is whether request is an unanswered call made on account's app.
func (book *callBook) holds(account string, request string) bool {
	book.lock.Lock()
	defer book.lock.Unlock()
	var each string
	for _, each = range book.open[account] {
		if each == request {
			return true
		}
	}
	return false
}

// ended drops request, answered or cancelled, from account's calls.
func (book *callBook) ended(account string, request string) {
	book.lock.Lock()
	defer book.lock.Unlock()
	var requests []string = book.open[account]
	var place int
	var each string
	for place, each = range requests {
		if each == request {
			requests = append(requests[:place:place], requests[place+1:]...)
			break
		}
	}
	if len(requests) == 0 {
		delete(book.open, account)
		return
	}
	book.open[account] = requests
}

// forget drops every call of account's, as they removed the bot.
func (book *callBook) forget(account string) {
	book.lock.Lock()
	defer book.lock.Unlock()
	delete(book.open, account)
}
