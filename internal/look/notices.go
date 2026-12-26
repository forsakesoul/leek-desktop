package look

import "time"

// Announcements show only in the plain look, so there are no veiled words.

// Notices is the words above and in place of the announcements of a share.
type Notices struct{ Head, Reading, None, Failed string }

// NoticeWords is nothing while veiled.
func (l Look) NoticeWords() Notices {
	if l.Veiled {
		return Notices{}
	}
	return Notices{Head: "公告", Reading: "正在读取…", None: "最近没有公告", Failed: "暂时取不到"}
}

var beijing = time.FixedZone("CST", 8*60*60)

// NoticeDay writes the day of at as seen from now, by the calendar of Beijing.
func (l Look) NoticeDay(at, now time.Time) string {
	if l.Veiled {
		return ""
	}
	at, now = at.In(beijing), now.In(beijing)
	day := func(t time.Time) string { return t.Format(time.DateOnly) }
	switch {
	case day(at) == day(now):
		return "今天"
	case day(at) == day(now.AddDate(0, 0, -1)):
		return "昨天"
	case at.Year() == now.Year():
		return at.Format("01-02")
	}
	return day(at)
}

// NoticeSpoken is what a screen reader says of one.
func (l Look) NoticeSpoken(title, day string) string {
	if l.Veiled {
		return ""
	}
	return title + "，" + day + "，在浏览器中打开"
}
