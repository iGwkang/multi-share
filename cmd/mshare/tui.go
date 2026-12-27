package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/multi-share/multi-share/internal/core"
	"github.com/spf13/cobra"
)

func newTUICmd() *cobra.Command {
	return &cobra.Command{
		Use:   "tui",
		Short: "启动四区域交互式终端面板",
		Run: func(cmd *cobra.Command, args []string) {
			eng, err := openEngine(true)
			if err != nil {
				printErrAndExit(err)
			}
			defer eng.Close()
			p := tea.NewProgram(initialTUIModel(eng), tea.WithAltScreen())
			if _, err := p.Run(); err != nil {
				printErrAndExit(err)
			}
		},
	}
}

type tickMsg time.Time

type tuiModel struct {
	eng       *core.Engine
	focus     int // 0=服务端与域 1=域内分享 2=我的分享
	cursor    int
	width     int
	height    int
	statusMsg string
}

func initialTUIModel(eng *core.Engine) tuiModel {
	return tuiModel{eng: eng, statusMsg: "按 Tab 切区，j/k 上下移动，r 刷新，q 退出"}
}

func (m tuiModel) Init() tea.Cmd {
	return tea.Tick(2*time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
	case tickMsg:
		return m, tea.Tick(2*time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q":
			return m, tea.Quit
		case "tab":
			m.focus = (m.focus + 1) % 3
			m.cursor = 0
		case "j", "down":
			m.cursor++
		case "k", "up":
			if m.cursor > 0 {
				m.cursor--
			}
		case "r":
			m.statusMsg = "已刷新 " + time.Now().Format("15:04:05")
		}
	}
	return m, nil
}

func (m tuiModel) View() string {
	border := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
	activeBorder := border.BorderForeground(lipgloss.Color("63"))

	// 左侧：服务端与域
	var leftLines []string
	leftLines = append(leftLines, lipgloss.NewStyle().Bold(true).Render("服务端与域"))
	for _, s := range m.eng.ListServerStatuses() {
		relayTag := "[仅P2P]"
		if s.Capabilities.RelayEnabled {
			relayTag = "[中转开]"
		}
		connMark := "○"
		if s.Connected {
			connMark = "●"
		}
		leftLines = append(leftLines, fmt.Sprintf("%s %s %s", connMark, s.Name, relayTag))
		for _, dn := range s.Domains {
			leftLines = append(leftLines, "  └ "+dn)
		}
	}
	if len(leftLines) == 1 {
		leftLines = append(leftLines, "(暂无服务端)")
	}
	leftStyle := border.Width(32).Height(16)
	if m.focus == 0 {
		leftStyle = activeBorder.Width(32).Height(16)
	}

	// 主视图：域内节点与分享
	var mainLines []string
	mainLines = append(mainLines, lipgloss.NewStyle().Bold(true).Render("域内在线节点与分享"))
	for _, dv := range m.eng.ListDomainViews() {
		mainLines = append(mainLines, fmt.Sprintf("[%s / %s] 在线节点:%d", dv.ServerName, dv.DomainName, len(dv.Peers)))
		for _, sh := range dv.Shares {
			mainLines = append(mainLines, fmt.Sprintf("  • %s (%s, %dB)", sh.Title, sh.Kind, sh.TotalSize))
		}
	}
	if len(mainLines) == 1 {
		mainLines = append(mainLines, "(暂未加入域或无可见分享)")
	}
	mainStyle := border.Width(52).Height(10)
	if m.focus == 1 {
		mainStyle = activeBorder.Width(52).Height(10)
	}

	// 我的分享
	var mineLines []string
	mineLines = append(mineLines, lipgloss.NewStyle().Bold(true).Render("我的分享"))
	shares, _ := m.eng.DB().ListLocalShares(context.Background(), "all")
	for _, s := range shares {
		mineLines = append(mineLines, fmt.Sprintf("• [%s] %s (%s)", s.Status, s.Title, s.VisibilityMode))
	}
	if len(mineLines) == 1 {
		mineLines = append(mineLines, "(暂无分享)")
	}
	mineStyle := border.Width(52).Height(5)
	if m.focus == 2 {
		mineStyle = activeBorder.Width(52).Height(5)
	}

	rightCol := lipgloss.JoinVertical(lipgloss.Left,
		mainStyle.Render(strings.Join(mainLines, "\n")),
		mineStyle.Render(strings.Join(mineLines, "\n")),
	)
	body := lipgloss.JoinHorizontal(lipgloss.Top, leftStyle.Render(strings.Join(leftLines, "\n")), rightCol)
	footer := lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render(
		fmt.Sprintf("NodeID: %s  |  %s", m.eng.NodeID()[:12], m.statusMsg),
	)
	return lipgloss.JoinVertical(lipgloss.Left, body, footer)
}
