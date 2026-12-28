package js

import (
	"math/big"
	"regexp"
	"strconv"
	"time"
)

// valueFormat describes the values of an input type that are points on a
// scale: numbers, dates and times.
type valueFormat struct {
	example string
	// parse returns where a value is on the scale, in units, or nil if it is
	// not valid.
	parse         func(string) *big.Rat
	unit          string // as in "a multiple of 7 days"; empty for numbers
	step          int64  // default distance between allowed values, in units
	origin        string // where steps are counted from by default
	after, before string // how messages compare values
	// periodic scales start again at their end, so min may be above max: from
	// 22:00 to 06:00 is a range.
	periodic bool
}

var valueFormats = map[string]valueFormat{
	"number":         {example: "12.5", parse: parseNumber, step: 1, origin: "0", after: "more", before: "less"},
	"date":           {example: "2026-01-31", parse: parseDate, unit: " days", step: 1, origin: "1970-01-01", after: "later", before: "earlier"},
	"month":          {example: "2026-01", parse: parseMonth, unit: " months", step: 1, origin: "1970-01", after: "later", before: "earlier"},
	"week":           {example: "2026-W05", parse: parseWeek, unit: " weeks", step: 1, origin: "1970-W01", after: "later", before: "earlier"},
	"time":           {example: "13:30", parse: parseClock, unit: " seconds", step: 60, origin: "00:00", after: "later", before: "earlier", periodic: true},
	"datetime-local": {example: "2026-01-31T13:30", parse: parseDateTime, unit: " seconds", step: 60, origin: "1970-01-01T00:00", after: "later", before: "earlier"},
}

var numberFormat = regexp.MustCompile(`^-?(\d+|\d*\.\d+)([eE][+-]?\d+)?$`)

// parseNumber parses a number as HTML writes it, or returns nil.
func parseNumber(s string) *big.Rat {
	if !numberFormat.MatchString(s) {
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	// Going through float64 keeps huge exponents from using up the memory.
	r, _ := new(big.Rat).SetString(strconv.FormatFloat(f, 'g', -1, 64))
	return r
}

const daySeconds = 24 * 60 * 60

// parseDate returns the days since 1970-01-01.
func parseDate(s string) *big.Rat {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return nil
	}
	return big.NewRat(t.Unix()/daySeconds, 1)
}

// parseMonth returns the months since the beginning of the calendar.
func parseMonth(s string) *big.Rat {
	t, err := time.Parse("2006-01", s)
	if err != nil {
		return nil
	}
	return big.NewRat(int64(t.Year())*12+int64(t.Month()), 1)
}

var weekFormat = regexp.MustCompile(`^(\d{4})-W(\d{2})$`)

// parseWeek returns the number of a week, counted from the one that has
// 1970-01-01 in it.
func parseWeek(s string) *big.Rat {
	m := weekFormat.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	year, _ := strconv.Atoi(m[1])
	week, _ := strconv.Atoi(m[2])
	// January 4 is always in the first week, and weeks start on Monday.
	jan4 := time.Date(year, time.January, 4, 0, 0, 0, 0, time.UTC)
	monday := jan4.AddDate(0, 0, (week-1)*7-(int(jan4.Weekday())+6)%7)
	if y, w := monday.ISOWeek(); y != year || w != week {
		return nil // not every year has a week 53
	}
	firstMonday := time.Date(1969, time.December, 29, 0, 0, 0, 0, time.UTC)
	return big.NewRat((monday.Unix()-firstMonday.Unix())/(7*daySeconds), 1)
}

var clockFormat = regexp.MustCompile(`^([01]\d|2[0-3]):([0-5]\d)(?::([0-5]\d(?:\.\d{1,3})?))?$`)

// parseClock returns the seconds since midnight.
func parseClock(s string) *big.Rat {
	m := clockFormat.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	hours, _ := strconv.ParseInt(m[1], 10, 64)
	minutes, _ := strconv.ParseInt(m[2], 10, 64)
	total := big.NewRat((hours*60+minutes)*60, 1)
	if seconds, ok := new(big.Rat).SetString(m[3]); ok {
		total.Add(total, seconds)
	}
	return total
}

// parseDateTime returns the seconds since 1970-01-01T00:00.
func parseDateTime(s string) *big.Rat {
	const dateLen = len("2006-01-02")
	if len(s) <= dateLen || (s[dateLen] != 'T' && s[dateLen] != ' ') {
		return nil
	}
	date, clock := parseDate(s[:dateLen]), parseClock(s[dateLen+1:])
	if date == nil || clock == nil {
		return nil
	}
	return clock.Add(clock, date.Mul(date, big.NewRat(daySeconds, 1)))
}
