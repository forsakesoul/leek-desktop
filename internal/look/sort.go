package look

// ChangeHead is the head of the change column, with the way it sorts.
func (l Look) ChangeHead(by int) string {
	head := l.Words().Change
	switch {
	case by > 0:
		return "↓ " + head
	case by < 0:
		return "↑ " + head
	}
	return head
}

// SortBy names the order the change column is in.
func (l Look) SortBy(by int) string {
	switch {
	case by < 0:
		return l.pick("按涨跌幅排序，从低到高", "Sort by change, low to high")
	case by > 0:
		return l.pick("按涨跌幅排序，从高到低", "Sort by change, high to low")
	}
	return l.pick("按涨跌幅排序，手动顺序", "Sort by change, manual order")
}

// ManualOrder leaves the sorted list for the order by hand.
func (l Look) ManualOrder() string { return l.pick("恢复手动顺序", "Back to manual order") }

// NowManual heads the undo of a drag.
func (l Look) NowManual() string { return l.pick("已转为手动顺序", "Now in manual order") }

// Top names what puts a row before the rest, or back among them.
func (l Look) Top(on bool) string {
	if on {
		return l.pick("取消置顶", "Unpin from top")
	}
	return l.pick("置顶", "Pin to top")
}

// Topped names the mark of a row that is before the rest.
func (l Look) Topped() string { return l.pick("已置顶", "Pinned to top") }
