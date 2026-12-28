package main

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type icalDate struct {
	time.Time
	day  bool
	wall time.Time // Original civil time, before resolving a clock change.
}

// Unicode CLDR 49, common/supplemental/windowsZones.xml, territory 001.
// See third_party/CLDR-LICENSE.
var windowsZones = map[string]string{
	"AUS Central Standard Time":       "Australia/Darwin",
	"AUS Eastern Standard Time":       "Australia/Sydney",
	"Afghanistan Standard Time":       "Asia/Kabul",
	"Alaskan Standard Time":           "America/Anchorage",
	"Alberta Standard Time":           "America/Edmonton",
	"Aleutian Standard Time":          "America/Adak",
	"Altai Standard Time":             "Asia/Barnaul",
	"Arab Standard Time":              "Asia/Riyadh",
	"Arabian Standard Time":           "Asia/Dubai",
	"Arabic Standard Time":            "Asia/Baghdad",
	"Argentina Standard Time":         "America/Buenos_Aires",
	"Astrakhan Standard Time":         "Europe/Astrakhan",
	"Atlantic Standard Time":          "America/Halifax",
	"Aus Central W. Standard Time":    "Australia/Eucla",
	"Azerbaijan Standard Time":        "Asia/Baku",
	"Azores Standard Time":            "Atlantic/Azores",
	"Bahia Standard Time":             "America/Bahia",
	"Bangladesh Standard Time":        "Asia/Dhaka",
	"Belarus Standard Time":           "Europe/Minsk",
	"Bougainville Standard Time":      "Pacific/Bougainville",
	"British Columbia Standard Time":  "America/Vancouver",
	"Canada Central Standard Time":    "America/Regina",
	"Cape Verde Standard Time":        "Atlantic/Cape_Verde",
	"Caucasus Standard Time":          "Asia/Yerevan",
	"Cen. Australia Standard Time":    "Australia/Adelaide",
	"Central America Standard Time":   "America/Guatemala",
	"Central Asia Standard Time":      "Asia/Bishkek",
	"Central Brazilian Standard Time": "America/Cuiaba",
	"Central Europe Standard Time":    "Europe/Budapest",
	"Central European Standard Time":  "Europe/Warsaw",
	"Central Pacific Standard Time":   "Pacific/Guadalcanal",
	"Central Standard Time":           "America/Chicago",
	"Central Standard Time (Mexico)":  "America/Mexico_City",
	"Chatham Islands Standard Time":   "Pacific/Chatham",
	"China Standard Time":             "Asia/Shanghai",
	"Cuba Standard Time":              "America/Havana",
	"Dateline Standard Time":          "Etc/GMT+12",
	"E. Africa Standard Time":         "Africa/Nairobi",
	"E. Australia Standard Time":      "Australia/Brisbane",
	"E. Europe Standard Time":         "Europe/Chisinau",
	"E. South America Standard Time":  "America/Sao_Paulo",
	"Easter Island Standard Time":     "Pacific/Easter",
	"Eastern Standard Time":           "America/New_York",
	"Eastern Standard Time (Mexico)":  "America/Cancun",
	"Egypt Standard Time":             "Africa/Cairo",
	"Ekaterinburg Standard Time":      "Asia/Yekaterinburg",
	"FLE Standard Time":               "Europe/Kiev",
	"Fiji Standard Time":              "Pacific/Fiji",
	"GMT Standard Time":               "Europe/London",
	"GTB Standard Time":               "Europe/Bucharest",
	"Georgian Standard Time":          "Asia/Tbilisi",
	"Greenland Standard Time":         "America/Godthab",
	"Greenwich Standard Time":         "Atlantic/Reykjavik",
	"Haiti Standard Time":             "America/Port-au-Prince",
	"Hawaiian Standard Time":          "Pacific/Honolulu",
	"India Standard Time":             "Asia/Calcutta",
	"Iran Standard Time":              "Asia/Tehran",
	"Israel Standard Time":            "Asia/Jerusalem",
	"Jordan Standard Time":            "Asia/Amman",
	"Kaliningrad Standard Time":       "Europe/Kaliningrad",
	"Korea Standard Time":             "Asia/Seoul",
	"Libya Standard Time":             "Africa/Tripoli",
	"Line Islands Standard Time":      "Pacific/Kiritimati",
	"Lord Howe Standard Time":         "Australia/Lord_Howe",
	"Magadan Standard Time":           "Asia/Magadan",
	"Magallanes Standard Time":        "America/Punta_Arenas",
	"Manitoba Standard Time":          "America/Winnipeg",
	"Marquesas Standard Time":         "Pacific/Marquesas",
	"Mauritius Standard Time":         "Indian/Mauritius",
	"Middle East Standard Time":       "Asia/Beirut",
	"Montevideo Standard Time":        "America/Montevideo",
	"Morocco Standard Time":           "Africa/Casablanca",
	"Mountain Standard Time":          "America/Denver",
	"Mountain Standard Time (Mexico)": "America/Mazatlan",
	"Myanmar Standard Time":           "Asia/Rangoon",
	"N. Central Asia Standard Time":   "Asia/Novosibirsk",
	"Namibia Standard Time":           "Africa/Windhoek",
	"Nepal Standard Time":             "Asia/Katmandu",
	"New Zealand Standard Time":       "Pacific/Auckland",
	"Newfoundland Standard Time":      "America/St_Johns",
	"Norfolk Standard Time":           "Pacific/Norfolk",
	"North Asia East Standard Time":   "Asia/Irkutsk",
	"North Asia Standard Time":        "Asia/Krasnoyarsk",
	"North Korea Standard Time":       "Asia/Pyongyang",
	"Omsk Standard Time":              "Asia/Omsk",
	"Pacific SA Standard Time":        "America/Santiago",
	"Pacific Standard Time":           "America/Los_Angeles",
	"Pacific Standard Time (Mexico)":  "America/Tijuana",
	"Pakistan Standard Time":          "Asia/Karachi",
	"Paraguay Standard Time":          "America/Asuncion",
	"Qyzylorda Standard Time":         "Asia/Qyzylorda",
	"Romance Standard Time":           "Europe/Paris",
	"Russia Time Zone 10":             "Asia/Srednekolymsk",
	"Russia Time Zone 11":             "Asia/Kamchatka",
	"Russia Time Zone 3":              "Europe/Samara",
	"Russian Standard Time":           "Europe/Moscow",
	"SA Eastern Standard Time":        "America/Cayenne",
	"SA Pacific Standard Time":        "America/Bogota",
	"SA Western Standard Time":        "America/La_Paz",
	"SE Asia Standard Time":           "Asia/Bangkok",
	"Saint Pierre Standard Time":      "America/Miquelon",
	"Sakhalin Standard Time":          "Asia/Sakhalin",
	"Samoa Standard Time":             "Pacific/Apia",
	"Sao Tome Standard Time":          "Africa/Sao_Tome",
	"Saratov Standard Time":           "Europe/Saratov",
	"Singapore Standard Time":         "Asia/Singapore",
	"South Africa Standard Time":      "Africa/Johannesburg",
	"South Sudan Standard Time":       "Africa/Juba",
	"Sri Lanka Standard Time":         "Asia/Colombo",
	"Sudan Standard Time":             "Africa/Khartoum",
	"Syria Standard Time":             "Asia/Damascus",
	"Taipei Standard Time":            "Asia/Taipei",
	"Tasmania Standard Time":          "Australia/Hobart",
	"Tocantins Standard Time":         "America/Araguaina",
	"Tokyo Standard Time":             "Asia/Tokyo",
	"Tomsk Standard Time":             "Asia/Tomsk",
	"Tonga Standard Time":             "Pacific/Tongatapu",
	"Transbaikal Standard Time":       "Asia/Chita",
	"Turkey Standard Time":            "Europe/Istanbul",
	"Turks And Caicos Standard Time":  "America/Grand_Turk",
	"US Eastern Standard Time":        "America/Indianapolis",
	"US Mountain Standard Time":       "America/Phoenix",
	"UTC":                             "Etc/UTC",
	"UTC+12":                          "Etc/GMT-12",
	"UTC+13":                          "Etc/GMT-13",
	"UTC-02":                          "Etc/GMT+2",
	"UTC-08":                          "Etc/GMT+8",
	"UTC-09":                          "Etc/GMT+9",
	"UTC-11":                          "Etc/GMT+11",
	"Ulaanbaatar Standard Time":       "Asia/Ulaanbaatar",
	"Venezuela Standard Time":         "America/Caracas",
	"Vladivostok Standard Time":       "Asia/Vladivostok",
	"Volgograd Standard Time":         "Europe/Volgograd",
	"W. Australia Standard Time":      "Australia/Perth",
	"W. Central Africa Standard Time": "Africa/Lagos",
	"W. Europe Standard Time":         "Europe/Berlin",
	"W. Mongolia Standard Time":       "Asia/Hovd",
	"West Asia Standard Time":         "Asia/Tashkent",
	"West Bank Standard Time":         "Asia/Hebron",
	"West Pacific Standard Time":      "Pacific/Port_Moresby",
	"Yakutsk Standard Time":           "Asia/Yakutsk",
	"Yukon Standard Time":             "America/Whitehorse",

	// Older Windows names and calendar display names.
	"Beijing Standard Time":         "Asia/Shanghai",
	"Calcutta Standard Time":        "Asia/Kolkata",
	"Central Time (US & Canada)":    "America/Chicago",
	"Coordinated Universal Time":    "Etc/UTC",
	"Eastern Time (US & Canada)":    "America/New_York",
	"Jerusalem Standard Time":       "Asia/Jerusalem",
	"Kamchatka Standard Time":       "Asia/Kamchatka",
	"Malay Peninsula Standard Time": "Asia/Kuala_Lumpur",
	"Mexico Standard Time":          "America/Mexico_City",
	"Mexico Standard Time 2":        "America/Mazatlan",
	"Mid-Atlantic Standard Time":    "Etc/GMT+2",
	"Mountain Time (US & Canada)":   "America/Denver",
	"Pacific Time (US & Canada)":    "America/Los_Angeles",
}

var titleLink = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://\S*?([).,;]*(?:\s|$))`)

// Read the clock with the offset before a transition. This picks the first
// occurrence in a fold. In a gap neither offset fits, so keep the first.
func localClock(wall time.Time, loc *time.Location) time.Time {
	_, before := wall.Add(-24 * time.Hour).In(loc).Zone()
	t := wall.Add(-time.Duration(before) * time.Second).In(loc)
	if _, after := t.Zone(); after != before {
		other := wall.Add(-time.Duration(after) * time.Second).In(loc)
		if _, offset := other.Zone(); offset == after {
			t = other
		}
	}
	if t.Day() != wall.Day() {
		return time.Time{} // A skipped civil date has no occurrence.
	}
	return t
}

// A separator inside a quoted parameter belongs to the parameter.
func cutICAL(s string, sep byte) (string, string) {
	quoted := false
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			quoted = !quoted
		} else if s[i] == sep && !quoted {
			return s[:i], s[i+1:]
		}
	}
	return s, ""
}

func parseDate(key, raw string) (icalDate, error) {
	zone := deskZone()
	for _, params := cutICAL(key, ';'); params != ""; {
		var param string
		param, params = cutICAL(params, ';')
		k, v, _ := strings.Cut(param, "=")
		if strings.EqualFold(k, "TZID") {
			var err error
			name := strings.Trim(v, "\"")
			if strings.HasPrefix(name, "(UTC") {
				_, name, _ = strings.Cut(name, ")")
			}
			name = strings.ReplaceAll(strings.Trim(strings.TrimSpace(name), "/"), "&amp;", "&")
			if name == "" {
				return icalDate{}, errConnect
			}
			if alias := windowsZones[strings.Replace(name, " Daylight Time", " Standard Time", 1)]; alias != "" {
				name = alias
			}
			zone, err = time.LoadLocation(name)
			if err != nil {
				return icalDate{}, errConnect
			}
		}
	}
	layout := "20060102T150405"
	day := len(raw) == 8
	if day {
		layout = "20060102"
		zone = time.UTC
	}
	if strings.HasSuffix(raw, "Z") {
		zone = time.UTC
		raw = strings.TrimSuffix(raw, "Z")
	}
	wall, err := time.Parse(layout, raw)
	t := localClock(wall, zone)
	if err != nil || t.IsZero() {
		return icalDate{}, errConnect
	}
	return icalDate{t, day, wall}, nil
}

type icalEvent struct {
	start, end       icalDate
	title, rule, uid string
	original         icalDate
	length           time.Duration
	until            time.Time
	except           map[int64]bool
	exceptDay        map[string]bool
	unsupported      bool
	extra            []time.Time
	cancelled        bool
}

var weekdays = map[string]int{"SU": 0, "MO": 1, "TU": 2, "WE": 3, "TH": 4, "FR": 5, "SA": 6}

// Read UNTIL before judging other parts of a series, in any file order.
func (e *icalEvent) readUntil() {
	for _, part := range strings.Split(e.rule, ";") {
		if value, ok := strings.CutPrefix(part, "UNTIL="); ok {
			end, err := parseDate("UNTIL", value)
			if err != nil {
				e.unsupported = true
				return
			}
			e.until = end.Time
			if end.day {
				y, m, d := end.Date()
				e.until = time.Date(y, m, d+1, 0, 0, 0, 0, e.start.Location()).Add(-time.Second)
			}
			return
		}
	}
}

// Walk periods in civil time. A normalized clock in a spring gap must never
// become the starting clock for the following day.
func (e icalEvent) expand(from, limit time.Time, budget *int, emit func(time.Time)) error {
	start := e.start.Time
	for _, t := range e.extra {
		emit(t)
	}
	if e.rule == "" {
		emit(start)
		return nil
	}
	freq := ""
	every, count, weekStart := 1, 0, 1
	month, monthDay, ordinal, weekday := 0, 0, 0, 0
	days := map[int]bool{}
	if !e.until.IsZero() && e.until.Before(limit) {
		limit = e.until
	}
	if limit.Before(from) {
		return nil
	}
	for _, part := range strings.Split(e.rule, ";") {
		k, v, _ := strings.Cut(part, "=")
		switch k {
		case "FREQ":
			freq = v
		case "COUNT", "INTERVAL", "BYMONTHDAY", "BYMONTH":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 1000000 {
				return errConnect
			}
			switch k {
			case "COUNT":
				count = n
			case "INTERVAL":
				every = n
			case "BYMONTHDAY":
				monthDay = n
			case "BYMONTH":
				month = n
			}
		case "UNTIL":
			continue
		case "WKST":
			var ok bool
			weekStart, ok = weekdays[v]
			if !ok {
				return errConnect
			}
		case "BYDAY":
			for _, d := range strings.Split(v, ",") {
				if len(d) < 2 {
					return errConnect
				}
				w, ok := weekdays[d[len(d)-2:]]
				if !ok {
					return errConnect
				}
				if len(d) > 2 {
					n, err := strconv.Atoi(d[:len(d)-2])
					if err != nil || n == 0 || n < -5 || n > 5 || d != v {
						return errConnect
					}
					ordinal, weekday = n, w
				} else {
					days[w] = true
				}
			}
		default:
			return errConnect
		}
	}
	if len(days) > 0 && freq != "DAILY" && freq != "WEEKLY" || ordinal != 0 && (freq != "MONTHLY" || monthDay != 0) ||
		month != 0 && (freq != "YEARLY" || month > 12) || monthDay != 0 && (monthDay > 31 || freq != "YEARLY" && freq != "MONTHLY") {
		return errConnect
	}
	y, m, d := start.Date()
	h, min, sec := e.start.wall.Clock()
	loc := start.Location()
	wall := func(year int, mon time.Month, day int) time.Time {
		return time.Date(year, mon, day, h, min, sec, 0, time.UTC)
	}
	if freq == "WEEKLY" && len(days) == 0 {
		days[int(start.Weekday())] = true
	}
	if monthDay == 0 {
		monthDay = d
		if month == 0 {
			month = int(m)
		}
	}
	// Skip whole periods when no COUNT needs to be consumed.
	fy, fm, fd := from.In(loc).Date()
	civil := func(y int, m time.Month, d int) int {
		return int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / daySeconds)
	}
	elapsed := civil(fy, fm, fd) - civil(y, m, d)
	offset := (int(start.Weekday()) + 7 - weekStart) % 7
	switch freq {
	case "DAILY":
	case "WEEKLY":
		elapsed = (elapsed + offset) / 7
	case "MONTHLY":
		elapsed = (fy-y)*12 + int(fm-m)
	case "YEARLY":
		elapsed = fy - y
	default:
		return errConnect
	}
	first := 0
	if count == 0 {
		first = max(0, elapsed/every-1)
	}
	visit := func(civil time.Time) bool {
		t := localClock(civil, loc)
		if t.IsZero() {
			return false
		}
		if t.After(limit) {
			return true
		}
		if t.Before(start) || len(days) > 0 && !days[int(t.Weekday())] {
			return false
		}
		emit(t)
		count--
		return count == 0
	}
	for n := first * every; ; n += every {
		*budget--
		if *budget < 0 {
			return errConnect
		}
		switch freq {
		case "DAILY":
			if visit(wall(y, m, d+n)) {
				return nil
			}
		case "WEEKLY":
			for j := 0; j < 7; j++ {
				if days[(weekStart+j)%7] && visit(wall(y, m, d-offset+n*7+j)) {
					return nil
				}
			}
		case "MONTHLY", "YEARLY":
			year, mon, last := y, m+time.Month(n), m+time.Month(n)
			if freq == "YEARLY" {
				year = y + n
				mon, last = time.Month(month), time.Month(month)
				if month == 0 {
					mon, last = 1, 12
				}
			}
			for ; mon <= last; mon++ {
				base := wall(year, mon, 1)
				if localClock(base, loc).After(limit) {
					return nil
				}
				day := monthDay
				if ordinal > 0 {
					day = 1 + (weekday-int(base.Weekday())+7)%7 + 7*(ordinal-1)
				}
				if ordinal < 0 {
					end := wall(year, mon+1, 0)
					day = end.Day() - (int(end.Weekday())-weekday+7)%7 + 7*(ordinal+1)
				}
				t := wall(year, mon, day)
				if t.Month() == base.Month() && visit(t) {
					return nil
				}
			}
		}
	}
}

func parseICS(data, id string, now time.Time) ([]feedEvent, error) {
	return parseFeed(data, id, now, new(int))
}

func parseFeed(data, id string, now time.Time, skipped *int) ([]feedEvent, error) {
	data = strings.ReplaceAll(data, "\r\n", "\n")
	data = strings.NewReplacer("\n ", "", "\n\t", "").Replace(data)
	data = strings.TrimSpace(strings.TrimPrefix(data, "\ufeff"))
	if !strings.HasPrefix(data, "BEGIN:VCALENDAR\n") || !strings.HasSuffix(data, "\nEND:VCALENDAR") {
		return nil, errConnect
	}
	var event *icalEvent
	var events, overrides []*icalEvent
	type occurrence struct {
		uid string
		at  int64
	}
	replaced := map[occurrence]bool{}
	unsupported := map[string]bool{}
	rows := []feedEvent{}
	limit := now.AddDate(0, 0, agendaDays)
	budget := 500000
	alarm, single := false, false
	for _, line := range strings.Split(data, "\n") {
		if line == "BEGIN:VEVENT" {
			if event != nil {
				return nil, errConnect
			}
			event = &icalEvent{except: map[int64]bool{}, exceptDay: map[string]bool{}, title: "Event"}
			single = true
			continue
		}
		if event == nil {
			continue
		}
		if line == "BEGIN:VALARM" {
			alarm = true
			continue
		}
		if line == "END:VALARM" {
			alarm = false
			continue
		}
		if alarm {
			continue
		}
		key, value := cutICAL(line, ':')
		field, _, _ := strings.Cut(key, ";")
		field = strings.ToUpper(field)
		if field == "RDATE" || field == "RRULE" {
			single = false
		}
		switch field {
		case "UID":
			event.uid = value
		case "DURATION":
			var err error
			event.length, err = icalDuration(value)
			if err != nil {
				event.unsupported = true
			}
		case "SUMMARY":
			value = strings.NewReplacer(`\n`, " ", `\N`, " ", `\,`, ",", `\;`, ";", `\\`, `\`).Replace(value)
			value = strings.Map(func(r rune) rune {
				if unicode.IsControl(r) {
					return ' '
				}
				return r
			}, value)
			// An address in a title may hold a private key. Leave the words.
			value = strings.TrimSpace(titleLink.ReplaceAllString(value, "link$1"))
			if value != "" && value != "link" && !strings.Contains(value, "://") {
				event.title = shorten(value, 240)
			}
		case "STATUS":
			event.cancelled = value == "CANCELLED"
		case "DTSTART", "DTEND", "EXDATE", "RDATE":
			for _, v := range strings.Split(value, ",") {
				d, err := parseDate(key, v)
				if err != nil {
					event.unsupported = true
					if field != "DTSTART" && field != "DTEND" {
						continue
					}
					// Keep the written time only to rule out old single events.
					d, _ = parseDate(field+";TZID=UTC", v)
				}
				switch field {
				case "DTSTART":
					event.start = d
				case "DTEND":
					event.end = d
				case "EXDATE":
					if d.day {
						event.exceptDay[v] = true
					} else {
						event.except[d.Unix()] = true
					}
				case "RDATE":
					event.extra = append(event.extra, d.Time)
				}
			}
		case "RRULE":
			event.rule = value
		case "RECURRENCE-ID":
			original, err := parseDate(key, value)
			ranged := strings.Contains(key, "RANGE=")
			single = single && !ranged
			if err != nil {
				// As written, to tell whether it could still show at that time.
				was, bad := parseDate("RECURRENCE-ID;TZID=UTC", value)
				single = single && bad == nil && was.Before(now.Add(-48*time.Hour))
			}
			if err != nil || ranged {
				event.unsupported = true
				event.rule = "unsupported"
			}
			event.original = original
		case "END":
			if value != "VEVENT" {
				continue
			}
			if !event.original.IsZero() {
				if event.uid == "" {
					return nil, errConnect
				}
				replaced[occurrence{event.uid, event.original.Unix()}] = true
			}
			if !event.end.IsZero() {
				event.length = event.end.Sub(event.start.Time)
				if event.length < 0 || event.start.day != event.end.day {
					event.unsupported = true
				}
			}
			if event.start.day && event.length%(24*time.Hour) != 0 {
				event.unsupported = true
			}
			if event.start.day && event.length == 0 {
				event.length = 24 * time.Hour
			}
			if event.rule != "" {
				event.readUntil()
				if len(event.extra) == 0 && !event.until.IsZero() && event.until.Add(event.length).Unix() < now.Unix()-daySeconds {
					event = nil
					continue
				}
			}
			if single && event.unsupported && !event.start.IsZero() &&
				event.start.Add(max(0, event.length)).Before(now.Add(-48*time.Hour)) {
				// Allow a day for the unknown offset beyond the agenda's one day lookback.
				event = nil
				continue
			}
			if event.unsupported && event.uid != "" && (event.rule != "" || !event.original.IsZero()) {
				unsupported[event.uid] = true
			}
			if !event.cancelled {
				if !event.original.IsZero() {
					overrides = append(overrides, event)
				} else {
					events = append(events, event)
				}
			}
			event = nil
		}
	}
	if event != nil {
		return nil, errConnect
	}
	*skipped += len(unsupported)
	// Resolve masters before moved instances, regardless of file order.
	for _, event := range append(events, overrides...) {
		if unsupported[event.uid] {
			continue
		}
		if event.unsupported || event.start.IsZero() {
			*skipped++
			continue
		}
		duration := event.length
		before := len(rows)
		seen := map[int64]bool{}
		from := now.Add(-24 * time.Hour).Add(-duration).Truncate(time.Second)
		err := event.expand(from, limit, &budget, func(t time.Time) {
			if seen[t.Unix()] || len(event.exceptDay) > 0 && event.exceptDay[t.In(event.start.Location()).Format("20060102")] {
				return
			}
			if event.original.IsZero() && replaced[occurrence{event.uid, t.Unix()}] || event.except[t.Unix()] || t.After(limit) || t.Add(duration).Unix() < now.Unix()-daySeconds {
				return
			}
			seen[t.Unix()] = true
			rows = append(rows, feedEvent{fmt.Sprintf("%s:%d", id, len(rows)), id, event.title, max(0, t.Unix()), t.Add(duration).Unix(), event.start.day, nil})
		})
		if err != nil {
			rows = rows[:before]
			if event.uid != "" {
				unsupported[event.uid] = true
			}
			*skipped++
			continue
		}
	}
	if len(rows) > maxAgendaEvents {
		// What is over or furthest away goes first, as with the Mac's calendars.
		over := func(e feedEvent) int {
			if e.End < now.Unix() {
				return 1
			}
			return 0
		}
		slices.SortStableFunc(rows, func(a, b feedEvent) int {
			return cmp.Or(cmp.Compare(over(a), over(b)), cmp.Compare(a.Start, b.Start))
		})
		rows = rows[:maxAgendaEvents]
		slices.SortStableFunc(rows, func(a, b feedEvent) int { return cmp.Compare(a.Start, b.Start) })
	}
	return rows, nil
}

var durationPattern = regexp.MustCompile(`^\+?P(?:([0-9]+)W|(?:([0-9]+)D)?(?:T(?:([0-9]+)H)?(?:([0-9]+)M)?(?:([0-9]+)S)?)?)$`)

func icalDuration(value string) (time.Duration, error) {
	parts := durationPattern.FindStringSubmatch(value)
	if parts == nil || strings.HasSuffix(value, "T") {
		return 0, errConnect
	}
	var total time.Duration
	for i, unit := range []time.Duration{7 * 24 * time.Hour, 24 * time.Hour, time.Hour, time.Minute, time.Second} {
		if parts[i+1] == "" {
			continue
		}
		n, err := strconv.ParseInt(parts[i+1], 10, 64)
		if err != nil || time.Duration(n) > (1<<63-1-total)/unit {
			return 0, errConnect
		}
		total += time.Duration(n) * unit
	}
	if total == 0 {
		return 0, errConnect
	}
	return total, nil
}
