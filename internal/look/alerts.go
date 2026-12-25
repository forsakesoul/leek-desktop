package look

import (
	"strings"

	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
)

func (l Look) AlertRules() string { return l.pick("提醒", "Alert rules") }

func (l Look) AddRule() string { return l.pick("添加提醒", "Add alert rule") }

// Kinds and Directions are the two choices of a rule, in the order of
// store.Rule's false and true.
func (l Look) Kinds() (price, change string) {
	return l.pick("价格", "latency"), l.pick("涨跌幅", "change")
}

func (l Look) Directions() (above, below string) {
	return l.pick("涨到", "above"), l.pick("跌到", "below")
}

func (l Look) Threshold() string { return l.pick("数值", "Threshold") }

func (l Look) ThresholdHint() string {
	return l.pick("涨跌幅带正负号，如 -3 表示下跌 3%", "A change takes its sign, such as -3")
}

func (l Look) RulesOff() string {
	return l.pick("提醒总开关已关闭", "Alert rules are switched off")
}

// NotificationsOff is why no alert gets through.
func (l Look) NotificationsOff() string {
	where := "Settings"
	if Mac {
		where = "System Settings"
	}
	return l.pick("系统不允许通知，提醒弹不出来；请在系统设置里打开", "Notifications are off; allow them in "+where)
}

// AlsoRules is added to the question of a removal that drops rules.
func (l Look) AlsoRules() string {
	return l.pick("提醒也会一起删除。", " Its alert rules go too.")
}

func (l Look) subject(r store.Rule) string {
	price, change := l.Kinds()
	above, below := l.Directions()
	kind, way := price, above
	if r.Change {
		kind = change
	}
	if r.Below {
		way = below
	}
	return kind + " " + way
}

// Rule is one rule as listed. Its target is dots while veiled.
func (l Look) Rule(r store.Rule) string {
	if l.Veiled {
		return l.subject(r) + " " + hidden
	}
	v := l.Own(r.Target)
	if r.Change {
		v += "%"
	}
	return l.subject(r) + " " + v
}

// Notice is the notification of a rule crossed at q. It stays with the
// system, so veiled it holds no name, code or number.
func (l Look) Notice(q quote.Quote, alias string, r store.Rule) (title, body string) {
	if l.Veiled {
		return AppName, strings.Join([]string{Alias(q.Code, alias), l.subject(r), "threshold"}, " ")
	}
	return q.Name, l.Rule(r) + "，现价 " + l.Value(q.Price, q.Decimals) + "（" + signed(q.Percent, 2) + "%）"
}
