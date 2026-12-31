package look

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"leek-desktop/internal/quote"
	"leek-desktop/internal/review"
)

// Reviews show only in the plain look, so their words have no veiled form.
// What can be met veiled, as a refused path, does.

// ReviewWords is every fixed string of the reviews.
type ReviewWords struct {
	Title, Write, Search, AllDates, AllStocks, Refresh, From, To, Back     string
	OpenEditor, AddStocks, Trash, Gone, Restore, Unfiled, Unreadable       string
	Reading, PickOne, Empty, NoMatch, Reversed, Clear                      string
	Date, Attach, Filter, Written, Future, Go, Cancel, Add, OK             string
	NoticeTitle, NoticeBody, NoticeApps, NoticeGo                          string
	AddNote, Held, TrashTitle, TrashNote, TrashGo, Today, NoneYet, NoBlank string
}

var reviewWords = ReviewWords{
	Title: "复盘", Write: "写复盘", Search: "搜索复盘", AllDates: "全部日期", AllStocks: "全部标的", Refresh: "刷新",
	From: "开始日期", To: "结束日期", Back: "返回",
	OpenEditor: "用编辑器打开", AddStocks: "加入自选股", Trash: "移到废纸篓", Gone: "已不在自选", Restore: "加回自选",
	Unfiled: "未归类", Unreadable: "读不了",
	Reading: "正在读取…", PickOne: "选一篇查看。", Empty: "还没有复盘。点“写复盘”，从今天开始。", NoMatch: "没有符合条件的复盘。",
	Reversed: "开始日期晚于结束日期。", Clear: "清除筛选",
	Date: "日期", Attach: "附上自选股（可不选）", Filter: "筛选", Written: "那天已经写过，会打开原来那篇，勾选不生效。",
	Future: "日期要填今天或更早的一天。", Go: "去写", Cancel: "取消", Add: "加入", OK: "好",
	NoticeTitle: "复盘保存在这台电脑上",
	NoticeBody:  "Probelet 不会上传复盘。文件是没有加密的 Markdown，会用你的默认应用打开。",
	NoticeApps:  "如果那个应用自带云同步或 AI 功能，它可能会读取或上传内容，请先在它的设置里确认。",
	NoticeGo:    "知道了，去写",
	AddNote:     "在文件末尾加一段；请先在编辑器里保存并关闭这篇。", Held: "持仓",
	TrashTitle: "移到废纸篓？", TrashNote: "可以从废纸篓找回。", TrashGo: "移到废纸篓",
	Today: "加入今天的复盘", NoneYet: "复盘还没提到", NoBlank: "还没写内容",
}

// ReviewWords is them for this system: Windows calls the trash its own way.
func (l Look) ReviewWords() ReviewWords {
	w := reviewWords
	if !Mac {
		w.Trash, w.TrashTitle, w.TrashGo, w.TrashNote = "移到回收站", "移到回收站？", "移到回收站", "通常可以从回收站找回。"
	}
	return w
}

// Reveal is the button that shows a file in the system's file manager.
func (l Look) Reveal() string {
	if Mac {
		return "在访达中显示"
	}
	return "在文件夹中显示"
}

// Range names a choice of date.
func (l Look) Range(value string) string {
	switch value {
	case "week":
		return "本周"
	case "month":
		return "本月"
	case "d90":
		return "近三个月"
	case "pick":
		return "自选日期"
	}
	return reviewWords.AllDates
}

var weekdays = []rune("日一二三四五六")

// Weekday is "周五" of "2026-12-25", "" of no day.
func (l Look) Weekday(day string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return ""
	}
	return "周" + string(weekdays[t.Weekday()])
}

// Stocked is a stock in a filter, saying so if it is listed no more.
func (l Look) Stocked(name string, listed bool) string {
	if listed {
		return name
	}
	return name + "（" + reviewWords.Gone + "）"
}

func (l Look) Reviews(n int) string      { return strconv.Itoa(n) + " 篇" }
func (l Look) Mentions(n int) string     { return "复盘提到 " + strconv.Itoa(n) + " 次 ›" }
func (l Look) DayReview(g string) string { return "这天的复盘：" + g }

// Reviewed is added to what a screen reader says of a day with a review.
func (l Look) Reviewed() string { return "，有复盘" }

func (l Look) AddTitle(day string) string {
	if day == "" {
		return "加入这篇复盘"
	}
	return "加入 " + day + " 的复盘"
}

// Trashed says which file is to go.
func (l Look) Trashed(key string) string { return key + "，整篇复盘。" }

// What can go wrong, in words that hold no path and nothing of a review.
func (l Look) ReviewError(err error) string {
	switch {
	case errors.Is(err, review.ErrPlace):
		return "这个位置不能放复盘：可能是链接、文件夹，或者在会同步到别处的位置。"
	case errors.Is(err, review.ErrChanged):
		return "这篇刚被改过，请再试一次。"
	case errors.Is(err, review.ErrUnsure):
		return "可能只写了一部分，请刷新核对。"
	case errors.Is(err, review.ErrFence):
		return "文中有没闭合的代码块，请先补上。"
	case errors.Is(err, review.ErrGone):
		return "这篇已经不在了。"
	case errors.Is(err, review.ErrFormat):
		return "不是 UTF-8 文本。"
	case errors.Is(err, review.ErrTooBig):
		return "超过 1 MiB。"
	}
	return "读写不了复盘文件。"
}

func (l Look) ReviewUnreadableToday() string { return "今天那篇读不了，没有另建。" }
func (l Look) ReviewSeveral() string         { return "那天有多篇复盘，请在列表里选一篇。" }
func (l Look) ReviewNotOpened() string       { return "没能用编辑器打开，请检查默认应用。" }
func (l Look) ReviewUnreadable() string      { return "那天那篇读不了，没有另建。" }

// ReviewNotTrashed is for a move that reported failure, after which the file
// may or may not be where it was.
func (l Look) ReviewNotTrashed() string {
	bin := "废纸篓"
	if !Mac {
		bin = "回收站"
	}
	return "没能确认移到" + bin + "，请检查原位置和" + bin + "。"
}

// ReviewNotSearched says why the list holds all of them under a search.
func (l Look) ReviewNotSearched(why string) string { return "没能搜索：" + why }

// PathRefused answers a path chosen in the folder of the reviews.
func (l Look) PathRefused() string {
	return l.pick("这是复盘文件夹，换一个位置。文件没有改动。", "That folder is reserved. Nothing was changed.")
}

// IndexLine is the line of the indexes at the head of a new review, "" with none.
func (l Look) IndexLine(quotes []quote.Quote) string {
	var parts []string
	for _, q := range quotes {
		names, ok := indexNames[q.Code]
		if !ok || !quoted(q) {
			continue
		}
		part := names[0] + " " + number(q.Price, 2)
		if q.PrevClose > 0 {
			part += " " + signed(q.Percent, 2) + "%"
		}
		parts = append(parts, part+"（"+q.Stamp()+"）")
	}
	if len(parts) == 0 {
		return ""
	}
	return "大盘：" + strings.Join(parts, "，")
}

// quoted says whether q holds a price that was had at a known time.
func quoted(q quote.Quote) bool { return !q.Bad && !q.Empty && !q.Time.IsZero() && q.Price > 0 }

// Recorded is the line under an instrument of today's review: the price and
// when it was, never how much is held. cost is 0 with no holding.
func (l Look) Recorded(q quote.Quote, cost float64) string {
	if !quoted(q) {
		return ""
	}
	plain := func(v float64) string { return strconv.FormatFloat(v, 'f', q.Decimals, 64) }
	line := "记录时：" + plain(q.Price) + "（" + q.Stamp() + "）"
	if q.PrevClose > 0 {
		line += "，涨跌 " + signed(q.Percent, 2) + "%"
	}
	if cost > 0 {
		line += "；成本 " + plain(cost) + "，浮盈 " + signed((q.Price/cost-1)*100, 2) + "%"
	}
	return line
}

// Backfilled heads a review written after its day.
func (l Look) Backfilled(today string) string { return "补写于 " + today }
