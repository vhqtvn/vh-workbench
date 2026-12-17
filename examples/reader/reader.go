// A deliberately small model of a message reader that reconnects after a
// disconnect. It exists to give the workbench a concrete problem to be used
// on; nothing in vhwb knows about it.
package main

import "fmt"

// Strategy is how the client catches up when it reconnects.
type Strategy string

const (
	Refetch  Strategy = "refetch"  // download everything again, show the newest
	Delta    Strategy = "delta"    // download only what is new, show the newest
	Anchored Strategy = "anchored" // download only what is new; follow the end only if the reader was at the end
)

var Strategies = []Strategy{Refetch, Delta, Anchored}

// Client is what the reader sees: a window of Height messages starting at Top.
type Client struct {
	Msgs   []int // message ids, oldest first
	Top    int   // index of the first visible message
	Height int
}

func (c *Client) bottom() int {
	if len(c.Msgs) > c.Height {
		return len(c.Msgs) - c.Height
	}
	return 0
}

func (c *Client) AtEnd() bool { return c.Top >= c.bottom() }

// Visible returns the ids of the first and last visible messages.
func (c *Client) Visible() (first, last int) {
	end := c.Top + c.Height
	if end > len(c.Msgs) {
		end = len(c.Msgs)
	}
	return c.Msgs[c.Top], c.Msgs[end-1]
}

// Reconnect brings the client up to date with the server and returns how
// many messages had to be transferred.
func (c *Client) Reconnect(s Strategy, server []int) (fetched int) {
	wasAtEnd := c.AtEnd()
	switch s {
	case Refetch:
		fetched = len(server)
	default:
		fetched = len(server) - len(c.Msgs)
	}
	c.Msgs = append([]int(nil), server...)
	if s != Anchored || wasAtEnd {
		c.Top = c.bottom()
	}
	return fetched
}

// LatencyMS is the modelled reconnect time: a fixed handshake plus transfer.
func LatencyMS(fetched int) int { return 20 + 9*fetched }

// Trial is one reconnect under stated conditions, and what was observed.
type Trial struct {
	Strategy            Strategy `json:"strategy"`
	History             int      `json:"history"`   // messages before the disconnect
	Arrived             int      `json:"arrived"`   // messages that arrived while disconnected
	ReadingAt           int      `json:"readingAt"` // id of the top visible message before; 0 = at the end
	Fetched             int      `json:"fetched"`
	LatencyMS           int      `json:"latencyMs"`
	BeforeFirst         int      `json:"beforeFirst"`
	BeforeLast          int      `json:"beforeLast"`
	AfterFirst          int      `json:"afterFirst"`
	AfterLast           int      `json:"afterLast"`
	WasAtEnd            bool     `json:"wasAtEnd"`
	PositionKept        bool     `json:"positionKept"`  // reading in the middle: same top message
	FollowsNewest       bool     `json:"followsNewest"` // reading at the end: newest message visible
	LatencyOK           bool     `json:"latencyOk"`
	PositionRequirement bool     `json:"positionOk"`
}

const LatencyBudgetMS = 200

// Run performs one trial. readingAt is the id of the message at the top of
// the window, or 0 to read at the end.
func Run(s Strategy, history, arrived, readingAt int) Trial {
	const height = 10
	msgs := make([]int, history)
	for i := range msgs {
		msgs[i] = i + 1
	}
	c := &Client{Msgs: msgs, Height: height}
	c.Top = c.bottom()
	if readingAt > 0 && readingAt-1 < c.bottom() {
		c.Top = readingAt - 1
	}
	t := Trial{Strategy: s, History: history, Arrived: arrived, ReadingAt: readingAt, WasAtEnd: c.AtEnd()}
	t.BeforeFirst, t.BeforeLast = c.Visible()

	server := make([]int, history+arrived)
	for i := range server {
		server[i] = i + 1
	}
	t.Fetched = c.Reconnect(s, server)
	t.LatencyMS = LatencyMS(t.Fetched)
	t.AfterFirst, t.AfterLast = c.Visible()

	t.PositionKept = t.AfterFirst == t.BeforeFirst
	t.FollowsNewest = t.AfterLast == history+arrived
	t.LatencyOK = t.LatencyMS <= LatencyBudgetMS
	if t.WasAtEnd {
		t.PositionRequirement = t.FollowsNewest
	} else {
		t.PositionRequirement = t.PositionKept
	}
	return t
}

func (t Trial) String() string {
	where := fmt.Sprintf("in the middle at #%d", t.BeforeFirst)
	if t.WasAtEnd {
		where = "at the end"
	}
	s := fmt.Sprintf("strategy=%s  history=%d  arrived=%d  reader %s\n", t.Strategy, t.History, t.Arrived, where)
	s += fmt.Sprintf("  fetched %d message(s), reconnect %d ms (budget %d ms)\n", t.Fetched, t.LatencyMS, LatencyBudgetMS)
	s += fmt.Sprintf("  before: #%d..#%d\n  after:  #%d..#%d\n", t.BeforeFirst, t.BeforeLast, t.AfterFirst, t.AfterLast)
	return s
}
