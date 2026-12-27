package scanner

import (
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

func TestWindowsInboxIdentitiesSurviveSourceOverrides(t *testing.T) {
	for _, name := range []string{
		"ZuneMusic", "WindowsAlarms", "Windows.Photos", "MSPaint", "WindowsCamera", "WindowsCalculator",
		"Paint", "WindowsNotepad", "ScreenSketch", "WindowsSoundRecorder",
	} {
		family := "Microsoft." + name + "_8wekyb3d8bbwe"
		if !IsWindowsInboxApp(model.AppEntry{Source: model.SourceInfo{MSIXFamily: " " + family + " "}}) ||
			!IsWindowsInboxApp(model.AppEntry{AppID: strings.ToUpper("msix." + family), Source: model.SourceInfo{Kind: "official_web"}}) {
			t.Errorf("missed Windows family %s", family)
		}
	}
	for _, family := range []string{
		"Microsoft.WindowsCalculator_1234567890abc", "Microsoft.WindowsCalculator.Pro_8wekyb3d8bbwe",
		"Microsoft.Office.OneNote_8wekyb3d8bbwe", "Microsoft.OutlookForWindows_8wekyb3d8bbwe",
		"NVIDIACorp.NVIDIAControlPanel_56jybvy8sckqj", "OpenAI.Codex_2p2nqsd0c76g0",
		"Microsoft.WindowsCamera", "Microsoft.Windows.Photos_8wekyb3d8bbwe.other",
	} {
		if IsWindowsInboxApp(model.AppEntry{DisplayName: "计算器", AppID: "msix." + family, Source: model.SourceInfo{MSIXFamily: family}}) {
			t.Errorf("incorrectly removed %s", family)
		}
	}
}

func TestWindowsInboxRequiresProductEvidence(t *testing.T) {
	const windows = "Microsoft® Windows® Operating System"
	const ms = "Microsoft Corporation"
	for _, app := range []model.AppEntry{
		{Publisher: ms, PEProductName: windows, ExeName: "calc.exe"},
		{Publisher: ms, PEProductName: "Microsoft® Windows® 操作系统", ExeName: "notepad.exe"},
		{Publisher: ms, PEProductName: "Windows Media Player", ExeName: "WMPLAYER.EXE"},
	} {
		if !IsWindowsInboxApp(app) {
			t.Errorf("missed Windows executable %+v", app)
		}
	}
	for _, app := range []model.AppEntry{
		{AppID: "portable.calculator", DisplayName: "计算器", ExeName: "calc.exe", InstallKind: model.InstallKindPortable},
		{DisplayName: "WordPad", ExeName: "wordpad.exe", Publisher: "Example", PEProductName: "WordPad"},
		{DisplayName: "Windows Media Player", Publisher: ms, ExeName: "viewer.exe"},
		{DisplayName: "TCPView", Publisher: ms, PEProductName: "Sysinternals TCPView"},
		{Publisher: "Example", PEProductName: windows, InstallKind: model.InstallKindInstaller},
		{DisplayName: "PowerToys", Publisher: ms, PEProductName: "Microsoft PowerToys"},
		{AppID: "portable.msix.microsoft.windowscalculator_8wekyb3d8bbwe"},
	} {
		if IsWindowsInboxApp(app) {
			t.Errorf("removed independent app %+v", app)
		}
	}
}
