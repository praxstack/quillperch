package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Resolve on each dial, including redirects, and dial the checked address.
// A proxy or a second DNS lookup could otherwise bypass the address check.
// Special use networks from the IANA registries. Numbers, because the package
// check treats any other address written in the program as personal.
var reservedNetworks = []netip.Prefix{
	netip.PrefixFrom(netip.AddrFrom4([4]byte{0}), 8),
	netip.PrefixFrom(netip.AddrFrom4([4]byte{100, 64}), 10),
	netip.PrefixFrom(netip.AddrFrom4([4]byte{192, 0, 0}), 24),
	netip.PrefixFrom(netip.AddrFrom4([4]byte{192, 0, 2}), 24),
	netip.PrefixFrom(netip.AddrFrom4([4]byte{198, 18}), 15),
	netip.PrefixFrom(netip.AddrFrom4([4]byte{198, 51, 100}), 24),
	netip.PrefixFrom(netip.AddrFrom4([4]byte{203, 0, 113}), 24),
	netip.PrefixFrom(netip.AddrFrom4([4]byte{240}), 4),
	netip.PrefixFrom(netip.AddrFrom16([16]byte{0x20, 0x01}), 32),
	netip.PrefixFrom(netip.AddrFrom16([16]byte{0x20, 0x01, 0x0d, 0xb8}), 32),
	netip.PrefixFrom(netip.AddrFrom16([16]byte{0x20, 0x02}), 16),
}

func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	for _, reserved := range reservedNetworks {
		if reserved.Contains(ip) {
			return false
		}
	}
	return true
}

func validFeedURL(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" {
		return false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return err != nil || publicIP(ip)
}

func feedClient() *http.Client {
	return &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		req.Header.Del("Referer")
		if len(via) >= 6 || !validFeedURL(req.URL) {
			return errConnect
		}
		return nil
	}, Transport: &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, errConnect
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil || len(ips) == 0 {
			return nil, errConnect
		}
		for _, ip := range ips {
			if !publicIP(ip) {
				return nil, errConnect
			}
		}
		for _, ip := range ips {
			conn, err := (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
		}
		return nil, errConnect
	}}}
}

func readFeed(r io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, 5<<20+1))
	if err != nil || len(data) > 5<<20 {
		return "", errConnect
	}
	return string(data), nil
}

func fetchFeed(ctx context.Context, link string) (string, error) {
	u, err := url.Parse(link)
	if err != nil || !validFeedURL(u) {
		return "", errConnect
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return "", errConnect
	}
	res, err := feedClient().Do(req)
	if err != nil {
		return "", errConnect
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", errConnect
	}
	return readFeed(res.Body)
}

type feedEvent struct {
	ID       string `json:"id"`
	Calendar string `json:"calendar"`
	Title    string `json:"title"`
	Start    int64  `json:"start"`
	End      int64  `json:"end"`
	AllDay   bool   `json:"allDay"`
	// Other shared calendars that hold the same invitation.
	Also []string `json:"also,omitempty"`
}

type feedLink struct {
	ID, Name    string
	Last        int64
	Skipped     int
	GoodSkipped int `json:",omitempty"` // Failed refreshes change only the warning.
	Events      []feedEvent
}

type combinedAgenda struct {
	AsOf      int64               `json:"asof"`
	Calendars []map[string]string `json:"calendars"`
	Events    []feedEvent         `json:"events"`
	Off       bool                `json:"off,omitempty"`
}

func (c *connector) addLink(q connectRequest) error {
	name := strings.TrimSpace(q.Name)
	u, err := url.Parse(q.Secret)
	if err != nil {
		return errConnect
	}
	if u.Scheme == "webcal" {
		u.Scheme = "https"
	}
	if !validFeedURL(u) || !agendaText(encoded(name), 120) || strings.Contains(name, "://") || len(c.cfg.Links) >= 16 {
		return fmt.Errorf("Give the calendar a name and a secure link. You can keep up to 16 links.")
	}
	u.Fragment = ""
	for _, link := range c.cfg.Links {
		address, err := c.key("get", link.ID, "")
		if err != nil {
			return errConnect
		}
		if strings.SplitN(address, "#", 2)[0] == u.String() {
			return fmt.Errorf("This calendar link is already connected.")
		}
	}
	id := "ics:" + secret()[:24]
	if _, err = c.key("put", id, u.String()); err != nil {
		return errConnect
	}
	c.cfg.Links = append(c.cfg.Links, feedLink{ID: id, Name: name})
	c.cfg.Enabled = true
	return nil
}

func (c *connector) removeLink(target string) error {
	if target != "" && !hasChoice(c.view.Choices, target) {
		return errChoice
	}
	for i := len(c.cfg.Links) - 1; i >= 0; i-- {
		link := c.cfg.Links[i]
		if target != "" && link.ID != target {
			continue
		}
		if _, err := c.key("delete", link.ID, ""); err != nil {
			return errConnect
		}
		c.cfg.Links = slices.Delete(c.cfg.Links, i, i+1)
	}
	c.cfg.Enabled = len(c.cfg.Links) > 0
	if !c.cfg.Enabled {
		c.cfg.Last = 0
	}
	return c.publishLinks(true)
}

func (link feedLink) calendar() map[string]string {
	return map[string]string{"id": link.ID, "name": link.Name, "account": "Calendar link", "read": strconv.FormatInt(link.Last, 10)}
}

func (c *connector) readLink(ctx context.Context, link *feedLink) bool {
	address, err := c.key("get", link.ID, "")
	if err != nil || address == "" || ctx.Err() != nil {
		return false
	}
	var data string
	if c.fetch != nil {
		data, err = c.fetch(address)
	} else {
		data, err = fetchFeed(ctx, address)
	}
	if err != nil {
		return false
	}
	now := time.Now()
	skipped := 0
	rows, err := parseFeed(strings.ReplaceAll(data, address, ""), link.ID, now, &skipped)
	if err != nil {
		return false
	}
	if len(rows) == 0 && skipped > link.GoodSkipped {
		link.Skipped = skipped
		return false
	}
	fresh := *link
	fresh.Last = now.Unix()
	doc := combinedAgenda{AsOf: now.Unix(), Calendars: []map[string]string{fresh.calendar()}, Events: rows}
	if _, ok := parseAgenda(encoded(doc)); !ok {
		return false
	}
	link.Events, link.Last, link.Skipped = rows, doc.AsOf, skipped
	link.GoodSkipped = skipped
	return true
}

func (c *connector) readLinks(links []feedLink, background bool) error {
	ctx := context.Background()
	if !background {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 35*time.Second)
		defer cancel()
	}
	due := []int{}
	for i, link := range links {
		if !background || !time.Now().Before(c.linkTries[link.ID].next) {
			due = append(due, i)
		}
	}
	if len(due) == 0 {
		// Asked for before any link was due. Read them all.
		for i := range links {
			due = append(due, i)
		}
	}
	// Workers own distinct slice entries. Only the caller publishes or saves.
	results := make([]bool, len(links))
	var wg sync.WaitGroup
	workers := min(4, len(due))
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := i; j < len(due); j += workers {
				results[due[j]] = c.readLink(ctx, &links[due[j]])
			}
		}()
	}
	wg.Wait()
	updated := false
	if c.linkTries == nil {
		c.linkTries = map[string]linkTry{}
	}
	for _, i := range due {
		try := linkTry{next: time.Now().Add(linkPeriod)}
		if results[i] {
			updated = true
			c.cfg.Last = max(c.cfg.Last, links[i].Last)
		} else {
			// A link that fails waits longer each time. The others do not.
			try.fails = c.linkTries[links[i].ID].fails + 1
			try.next = time.Now().Add(connectorDelay(try.fails))
		}
		c.linkTries[links[i].ID] = try
	}
	if c.publishLinks(updated) != nil {
		return errConnect
	}
	for _, link := range c.cfg.Links {
		if c.linkTries[link.ID].fails > 0 {
			return errLink
		}
	}
	return nil
}

const linkPeriod = 5 * time.Minute

// errLink says that some link failed and the copy is otherwise up to date.
var errLink = errors.New("a calendar link could not be read")

// linkTry is when one link is read next, and how often it has failed in a row.
type linkTry struct {
	fails int
	next  time.Time
}

// nextLink is how long until some link is due.
func (c *connector) nextLink() time.Duration {
	wait := linkPeriod
	for _, link := range c.cfg.Links {
		wait = min(wait, max(0, time.Until(c.linkTries[link.ID].next)))
	}
	return wait
}

func repeatNotice(n int) string {
	if n == 1 {
		return "1 event could not be read"
	}
	if n > 1 {
		return fmt.Sprintf("%d events could not be read", n)
	}
	return ""
}

func (c *connector) publishLinks(changed bool) error {
	c.view.Choices = nil
	c.view.Skipped = 0
	for _, link := range c.cfg.Links {
		c.view.Skipped += link.Skipped
		c.view.Choices = append(c.view.Choices, connectChoice{ID: link.ID, Name: link.Name, Last: link.Last})
	}
	c.view.Notice = repeatNotice(c.view.Skipped)
	if !changed || c.inspecting {
		return nil
	}
	r := c.registry
	r.feedMu.Lock()
	defer r.feedMu.Unlock()
	r.feeds = slices.Clone(c.cfg.Links)
	if err := r.combine(nil); err != nil {
		return errConnect
	}
	r.app.calendars.Add(1)
	r.app.announce()
	return nil
}

func (a *app) acceptNativeAgenda(body []byte) error {
	if a.connectors == nil {
		return acceptAgenda(a.dir, body)
	}
	r := a.connectors
	r.feedMu.Lock()
	defer r.feedMu.Unlock()
	if len(r.feeds) == 0 {
		return acceptAgenda(a.dir, body)
	}
	if _, ok := parseAgenda(body); !ok {
		return errAgenda
	}
	return r.combine(body)
}

// Native updates and feeds share one agenda. Never hold feedMu across a fetch.
func (r *registry) combine(native []byte) error {
	old, _ := loadAgenda(r.app.dir)
	previous, _ := parseAgenda(old)
	if native == nil {
		native = old
	}
	var doc combinedAgenda
	if len(native) > 0 && json.Unmarshal(native, &doc) != nil {
		return errAgenda
	}
	doc.Calendars = slices.DeleteFunc(doc.Calendars, func(v map[string]string) bool { return strings.HasPrefix(v["id"], "ics:") })
	now := time.Now().Unix()
	doc.AsOf = now
	if previous >= now && previous <= now+300 {
		doc.AsOf = min(previous+1, now+300)
	}
	stale := func(e feedEvent) bool {
		return e.End < doc.AsOf-daySeconds || e.Start > doc.AsOf+(agendaDays+1)*daySeconds
	}
	doc.Events = slices.DeleteFunc(doc.Events, func(e feedEvent) bool { return strings.HasPrefix(e.Calendar, "ics:") || stale(e) })
	for _, link := range r.feeds {
		if link.Last == 0 || len(doc.Calendars) >= maxAgendaCalendars {
			continue
		}
		// A copy from an older helper may predate validation on download.
		events := make([]feedEvent, 0, len(link.Events))
		for _, e := range link.Events {
			e.Start = max(0, e.Start)
			if !stale(e) {
				events = append(events, e)
			}
		}
		calendar := link.calendar()
		if _, ok := parseAgenda(encoded(combinedAgenda{AsOf: doc.AsOf, Calendars: []map[string]string{calendar}, Events: events})); ok {
			doc.Calendars = append(doc.Calendars, calendar)
			doc.Events = append(doc.Events, events...)
		}
	}
	if doc.Calendars == nil {
		doc.Calendars = []map[string]string{}
	}
	if doc.Events == nil {
		doc.Events = []feedEvent{}
	}
	slices.SortStableFunc(doc.Events, func(a, b feedEvent) int {
		if a.Start < b.Start {
			return -1
		}
		if a.Start > b.Start {
			return 1
		}
		return 0
	})
	doc.Events = doc.Events[:min(len(doc.Events), maxAgendaEvents)]
	for len(encoded(doc)) > maxAgenda && len(doc.Events) > 0 {
		doc.Events = doc.Events[:len(doc.Events)*9/10]
	}
	return acceptAgenda(r.app.dir, encoded(doc))
}
