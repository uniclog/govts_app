package node

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"slices"
	"sync"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

const (
	maxSurveys = 100
	// maxReports is how many reports of one survey a server passes on.
	maxReports = 2000
	// surveyPause is the least time between two surveys of one root.
	surveyPause = time.Second
)

// ErrNotRoot means that other servers would not answer a survey.
var ErrNotRoot = errors.New("this server is not a root of the network")

type surveyBody struct {
	Req  network.Signed `json:"req"`
	Hops int            `json:"hops"`
}

type reportBody struct {
	Report []byte `json:"report"`
}

// survey is a request for reports on its way through this server.
type survey struct {
	from    *peer         // nil for our own
	reports chan<- []byte // for our own
	passed  int
}

// counters are numbers that only grow. They have a lock of their own, so they
// can be used with and without Node.mu.
type counters struct {
	mu     sync.Mutex
	values map[string]int64
}

func (c *counters) add(name string, count int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.values[name] += count
}

func (c *counters) copy() map[string]int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	result := make(map[string]int64, len(c.values))
	for name, value := range c.values {
		result[name] = value
	}
	return result
}

// Report describes this server and its connections now.
func (n *Node) Report() network.Report {
	return n.report(nil)
}

func (n *Node) report(request *network.Survey) network.Report {
	report := network.Report{
		ID: n.id, Survey: time.Now().UnixMilli(), Started: n.started.UnixMilli(), Version: n.software,
		Links: []network.Link{}, Trees: []network.TreePlace{}, Routes: []network.Route{}, Total: n.counters.copy(),
	}
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	values := map[string]int64{"process.goroutines": int64(runtime.NumGoroutine()), "process.heap_bytes": int64(memory.HeapAlloc)}
	if n.store != nil {
		if mail, queued, err := n.store.counts(); err == nil {
			values["mail.stored"], values["mail.waiting"] = int64(mail), int64(queued)
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	report.Roles, report.Addrs = n.own.Roles, n.own.Addrs
	neighbours := 0
	for _, p := range n.peers {
		if p.neighbour {
			neighbours++
		}
		report.Links = append(report.Links, network.Link{
			To: p.id, Outgoing: p.outgoing, Neighbour: p.neighbour, Visit: p.visit, Since: p.since.UnixMilli(),
			Weight: p.weight.value, Ping: p.lastPing.Microseconds(), Messages: p.messages.Load(), Frames: p.frames.Load(),
		})
	}
	slices.SortFunc(report.Links, func(a, b network.Link) int {
		if a.Neighbour != b.Neighbour { // the more important ones first
			if a.Neighbour {
				return -1
			}
			return 1
		}
		return slices.Compare(a.To[:], b.To[:])
	})
	if len(report.Links) > network.MaxReportLinks {
		report.Links, report.Cut = report.Links[:network.MaxReportLinks], true
	}
	for _, t := range n.trees {
		report.Trees = append(report.Trees, network.TreePlace{Root: t.root, Cost: t.hello.Cost, Path: slices.Clone(t.hello.Path)})
	}
	now := time.Now()
	n.routes.each(now, func(to, via network.ID) bool { // the last used first
		if len(report.Routes) == network.MaxReportRoutes {
			report.Cut = true
			return false
		}
		report.Routes = append(report.Routes, network.Route{To: to, Via: via})
		return true
	})
	attached, mailboxes := 0, 0
	for _, h := range n.hosted {
		if h.attached() {
			attached++
		}
		if h.hasMailbox(now) {
			mailboxes++
		}
	}
	for name, value := range map[string]int{
		"links.all": len(n.peers), "links.neighbours": neighbours, "known.servers": len(n.known.servers), "known.users": n.addresses.len(),
		"known.routes": n.routes.len(), "known.missing": n.missing.len(), "search.running": len(n.searches), "mail.sending": len(n.sending),
		"mail.passing": n.transits.len(), "servers.banned": n.banned.len(), "blocked.all": len(n.blocks), "servers.unreachable": n.unreachable.len(),
		"users.attached": attached, "users.mailboxes": mailboxes, "users.online": len(n.sessions),
	} {
		values[name] = int64(value)
	}
	report.Now = values
	if request != nil {
		report.Clients = n.clientChanges(*request, now, report)
	}
	return report
}

// Survey asks all servers for reports and passes them on until ctx ends. Only
// a root gets answers. A server with an older version does not answer either.
func (n *Node) Survey(ctx context.Context, collect func(network.Report)) error {
	return n.survey(ctx, network.Survey{}, collect)
}

// PanelSurvey requests the directory and session journal in the same round
// as the topology. A local report needs no wire-size limit.
func (n *Node) PanelSurvey(ctx context.Context, after int64, resume map[network.ID]int64, collect func(network.Report)) error {
	collect(n.report(&network.Survey{Root: n.id, Clients: true}))
	return n.survey(ctx, network.Survey{Clients: true, After: after, Resume: resume}, collect)
}

func (n *Node) survey(ctx context.Context, request network.Survey, collect func(network.Report)) error {
	if n.tree(n.id) == nil {
		return ErrNotRoot
	}
	now := time.Now()
	request.Root, request.Enc, request.Issued = n.id, n.surveyKey.Public(), now.UnixMilli()
	signed, err := network.SignSurvey(n.key, request, now)
	if err != nil {
		return err
	}
	id, reports := wire.NewRequestID(), make(chan []byte, maxReports)
	n.mu.Lock()
	n.surveys.put(id, &survey{reports: reports}, now.Add(network.SurveyTTL))
	for _, p := range n.neighbours(nil) {
		p.post("survey", id, surveyBody{Req: signed, Hops: circleHops})
	}
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		defer n.mu.Unlock()
		n.surveys.delete(id)
	}()
	for {
		select {
		case sealed := <-reports:
			if report, err := n.surveyKey.Open(request, sealed); err == nil && report.ID != n.id {
				collect(report)
			}
		case <-ctx.Done():
			return nil
		case <-n.ctx.Done():
			return n.ctx.Err()
		}
	}
}

// handleSurvey answers a root and passes its request on.
func (n *Node) handleSurvey(p *peer, frame wire.Frame) {
	id, now := frame.Request(), time.Now()
	var body surveyBody
	if json.Unmarshal(frame.Body, &body) != nil || body.Hops < 1 || body.Hops > circleHops || !p.neighbour {
		p.refuse(id, codeRefused, "wrong survey")
		return
	}
	n.mu.Lock()
	_, seen := n.surveys.get(id, now)
	n.mu.Unlock()
	if seen {
		return // it came by two ways, as it should
	}
	request, err := network.OpenSurvey(body.Req, now)
	if errors.Is(err, network.ErrSignature) || errors.Is(err, network.ErrInvalid) {
		n.punish(p, err)
		return
	}
	if err != nil {
		return
	}
	n.mu.Lock()
	t := n.tree(request.Root)
	// Every survey is newer than the one before, so an old one cannot be used
	// again to load the network.
	if t == nil || t.root == n.id || request.Issued < t.surveyed+surveyPause.Milliseconds() {
		n.mu.Unlock()
		return
	}
	t.surveyed = request.Issued
	n.surveys.put(id, &survey{from: p}, now.Add(network.SurveyTTL))
	if body.Hops--; body.Hops > 0 {
		for _, next := range n.neighbours(p) {
			next.post("survey", id, body)
		}
	}
	n.mu.Unlock()
	n.work(func() {
		var details *network.Survey
		if request.Clients {
			details = &request
		}
		if sealed, err := network.SealReport(n.key, request, n.report(details)); err == nil {
			p.post("report", id, reportBody{sealed})
		}
	})
}

// handleReport returns a report to where the survey came from.
func (n *Node) handleReport(p *peer, frame wire.Frame) {
	var body reportBody
	if json.Unmarshal(frame.Body, &body) != nil || network.CheckSealedReport(body.Report) != nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	asked, ok := n.surveys.get(frame.Request(), time.Now())
	if !ok || asked.passed >= maxReports || p == asked.from {
		return
	}
	asked.passed++
	if asked.from != nil {
		asked.from.post("report", frame.Request(), body)
		return
	}
	select {
	case asked.reports <- body.Report:
	default:
	}
}
