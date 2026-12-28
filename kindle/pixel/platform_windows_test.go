package main

import (
	"flag"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// These tests use something that Windows does not have. Everything else has to
// pass here too.
var notOnWindows = map[string]string{
	"shell scripts that stand in for ssh, sh and a Kindle": `
		TestASlowPairingCanCleanUp TestBackupFailure TestBackupSpaceMessage TestDiscoveryFallback
		TestDoctorOldOrMissingTile TestFreshMarkerBeforeDelete TestKindle TestKindleMCP TestKindleStatus
		TestKindleMoves TestKindlePairingRestartsBothDesks TestMaintenanceLockRefused
		TestMissingOrAmbiguousKindleOnlyTriesSavedAddress TestNewHardwareOrNoLinkDoesNotBlockSSH
		TestOldBackupsKeepTheWritingOnly TestPairingOverSSHLooksForPythonFirst TestReaderControls
		TestScreenProbe TestSSHFailuresSayWhatToDo TestSetupAndUninstall TestSetupBusy TestSetupFirstVisit
		TestSetupListsAChangedTileAgain TestSetupPairedBeforeFirstStart
		TestSyncAddressBeforeOldAddressWithOriginalPin TestUSBReaderOpen TestUninstallStaging`,
	"linked note folders, which are off in this helper": `
		TestAgentCannotChooseFoldersOrPairing TestConnectCommands TestDismissCopyNotice
		TestFolderCommands TestFolderMCP TestNotesOwnedAndOptIn TestNotesPlainOutput
		TestStatusReportsNotesProblem TestWeeklyNoteCommand`,
	"a stand-in helper on a Unix socket": `
		TestADeadSocketDoesNotStopPairing TestCardImportStopsAfterConfirmedBatch TestCommandsSendTheirPageAction TestDeskScreenshot
		TestOddRepliesAreErrors TestPairStoppedMeanwhileTellsTheTruth TestRepliesBecomeExitCodes`,
	"Unix paths, the TZ setting or a program without .exe": `
		TestBuilder TestDefaultSocket TestDeskTimeZoneDecidesTheDay`,
}

func skipHere() {
	flag.Parse()
	var names []string
	for _, tests := range notOnWindows {
		names = append(names, strings.Fields(tests)...)
	}
	flag.Set("test.skip", "^("+strings.Join(names, "|")+")$")
}

// askToStop uses the helper's own way, since Windows cannot ask a program that
// has no window.
func askToStop(*exec.Cmd) { (&tool{client: newClient(defaultSocket())}).closeMac() }

func interrupt(t *testing.T) { t.Skip("a Windows program cannot send itself Control-C alone") }

func holdLock(t *testing.T, f *os.File) {
	if lockTaken(f) {
		t.Fatal("the lock was taken already")
	}
}
