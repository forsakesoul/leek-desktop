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

// SortBy names the order the change column is in, or for the order by hand
// the one a click brings.
func (l Look) SortBy(by int) string {
	switch {
	case by < 0:
		return l.pick("按涨跌幅排序，从低到高", "Sort by change, low to high")
	case by > 0:
		return l.pick("按涨跌幅排序，从高到低", "Sort by change, high to low")
	}
	return l.pick("按涨跌幅排序，默认顺序", "Sort by change, default order")
}

// ManualOrder leaves the sorted list for the order by hand.
func (l Look) ManualOrder() string { return l.pick("恢复手动顺序", "Back to manual order") }
