package look

import (
	"strconv"
	"strings"

	"leek-desktop/internal/vscode"
)

// What the import dialog says. Veiled it restores a config, and names no
// file, program or code.

func (l Look) ImportEntry() string { return l.pick("从 VS Code 导入…", "Restore config…") }

func (l Look) ImportTitle() string { return l.pick("从 VS Code 导入", "Restore config") }

func (l Look) ChooseFile() string { return l.pick("选择其他文件…", "Choose file…") }

func (l Look) ImportNow() string { return l.pick("导入", "Restore") }

func (l Look) TakeHoldings() string { return l.pick("同时导入持仓", "Include capacity settings") }

// Found is one line of the preview. has is false for a missing key.
func (l Look) count(plain, veiled string, n int, has, some bool) string {
	v := strconv.Itoa(n)
	if !has {
		v = l.pick("未找到，保留现有的", "not found, kept as is")
		if some {
			v = l.pick("未找到，仍在自选里的保留", "not found, kept for what stays listed")
		}
	}
	return l.pick(plain, veiled) + l.pick("：", ": ") + v
}

// Preview is what a file holds and what taking it does.
func (l Look) Preview(p vscode.Plan, lostHeld, lostRules int) []string {
	held := len(p.StockHeld) + len(p.FundHeld)
	lines := []string{
		l.count("股票", "Services", len(p.Stocks), p.HasStocks, false),
		l.count("基金", "Jobs", p.Funds(), p.HasFunds, false),
		l.count("分组", "Job groups", len(p.Groups), p.HasFunds, false),
		l.count("股票持仓", "Service capacities", len(p.StockHeld), p.HasStockHeld, lostHeld > 0),
		l.count("基金持仓", "Job capacities", len(p.FundHeld), p.HasFundHeld, lostHeld > 0),
		l.count("提醒", "Alert rules", p.AlertCount(), p.HasAlerts, lostRules > 0),
	}
	if p.Newer {
		lines = append(lines, l.pick("发现插件 4.x 的持仓数据，它的结构这里读不了。默认只导入自选。",
			"A newer layout was found that cannot be read. Capacity settings are left out unless included."))
		if held == 0 {
			lines = append(lines, l.pick("旧格式里没有可导入的持仓。", "There are no older capacity settings to include."))
		}
	}
	if lostHeld+lostRules > 0 {
		lines = append(lines, l.pick("会一起删除现有的持仓 "+strconv.Itoa(lostHeld)+" 条、提醒 "+strconv.Itoa(lostRules)+" 条。",
			"Removes "+strconv.Itoa(lostHeld)+" capacity settings and "+strconv.Itoa(lostRules)+" alert rules you have now."))
	}
	return append(lines, l.pick("找到的部分会整体替换现有数据，写入前先备份。", "What is found replaces what is here. A copy is kept first."))
}

func (l Look) reason(r vscode.Reason) string {
	switch r {
	case vscode.Repeated:
		return l.pick("重复", "repeated")
	case vscode.SoldOut:
		return l.pick("已清仓，不导入持仓", "retired")
	case vscode.NotHoldable:
		return l.pick("期货和指数不支持持仓", "cannot have a capacity")
	case vscode.NoCost:
		return l.pick("缺成本价，请手动录入", "no base, set by hand")
	case vscode.NoQuantity:
		return l.pick("缺份额，请手动录入", "no units, set by hand")
	case vscode.NotListed:
		return l.pick("有持仓但不在自选里", "capacity without an entry")
	}
	return l.pick("无法识别", "not understood")
}

// Skipped is what is left behind, by reason: veiled, only how many.
func (l Look) Skipped(skips []vscode.Skip) []string {
	var out []string
	for r := vscode.Unrecognized; r <= vscode.NotListed; r++ {
		var codes []string
		for _, s := range skips {
			if s.Reason == r {
				codes = append(codes, s.Code)
			}
		}
		if len(codes) == 0 {
			continue
		}
		what := strings.Join(codes, "、")
		if l.Veiled {
			what = strconv.Itoa(len(codes))
		}
		out = append(out, l.pick("跳过（", "Skipped (")+l.reason(r)+l.pick("）：", "): ")+what)
	}
	return out
}
