package main

import (
	"flag"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests ask for something that Windows or its helper does not have.
// Everything else has to pass here too.
var notOnWindows = map[string]string{
	"file modes, which Go cannot read on Windows": `
		TestACodePairsTwoDesksAndSyncStarts TestAFailedSaveIsNotAnAbsentMac
		TestFeedBoundariesAndPermissions TestPairingSurvivesKindleRestart
		TestPictureLimitsAndPrivateFolder TestReplaceFileReportsAFolderThatCannotBeSynced
		TestSendDeskPicture TestTheFirstMeetingCanBeUndone TestUnusedPictures`,
	"os.SameFile on a file that was replaced since": `
		TestQuietRoundsDoNotWriteTheStatus`,
	"a Unix socket or a link to a zone file": `
		TestControlDropsAStalledBody TestControlSocketOwnership TestTheDeskFollowsTheTimeZone`,
	"the Kindle's own screen, power and process control": `
		TestAppSwitchWhileReadbackIsPending TestDisplayMarkerBoot TestHoldRestartsIdleWindow
		TestIdleLowBatteryNeverToggles TestLeaseBeforeWakeReport TestMissedDisplayReads
		TestMissedPowerPolls TestPowerTransitions TestScriptLauncherPasses TestSuspendClocks
		TestWatchdogBoundaries TestWatchdogParentDeath`,
	"linked note folders, which are off here (see notesHere)": `
		TestCaptureDeletionSurvivesRollback TestConnectListKeepsDetailsPrivate
		TestConnectPanelAndReader TestConnectReadOnlyCheckAndDraft TestConnectStatusAcrossSync
		TestCopyNoticeFolderReturns TestCopyNoticesAcrossLinks TestDailyEditedStoppedExport
		TestDailyMatchingEditImportsTick TestDailyNeedsFullDate TestDailyOtherDayAfterRelink
		TestDailyRecoverBody TestDailyReflectionCRLF TestDailyRefusesAmbiguousMarkers
		TestDailyStaleBlock TestDailyStoppedExport TestDailyStoppedPriorityReverted
		TestDailyTickBelongsToItsText TestDailyTokens TestDailyUnknownBase
		TestDailyWaitForExistingNote TestDeliveredThoughtCannotReopen
		TestDeliveryWaitsForWritableInbox TestHeldCheckInDailyScan TestHeldFolderCopied
		TestHeldFolderMoved TestHeldInMovedSubfolder TestHeldInterruptedCheck
		TestHeldRedirectedFolder TestInboxCollisionAfterDelivery
		TestInboxCrashBeforeReceiptAndTick TestInboxRenameAndRecovery TestLocalRetry
		TestMarkdownFolderOffer TestMissingCopyDirectoryStaysQuiet
		TestNoPinCanOverwritePersonalCard TestNoteChangedTime TestNoteCopyIsSeparate
		TestNoteCopyNoticeFits TestNoteFailedCreateCleanup TestNoteFileRecheck
		TestNoteFolderBoundaries TestNoteLeftovers TestNoteMissingInboxParents
		TestNoteRecoverAcrossMidnight TestNoteRecoverBeforeNextWrite TestNotesDaily TestNotesPaths
		TestNotesPinnedReview TestNotesProblemInMacStatus TestNotesReceiptAndMerge
		TestNotesWaitQuietlyForTheNewDay TestOwnedNoteStaysSeparate
		TestPinAndReviewAcrossOldPeerUpgrade TestPinReorderKeepsEachGrade
		TestSplitFullCaptureLists TestUnlinkAfterInterruptedRefresh`,
}

func TestMain(m *testing.M) {
	flag.Parse()
	var names []string
	for _, tests := range notOnWindows {
		names = append(names, strings.Fields(tests)...)
	}
	skip := "^(" + strings.Join(names, "|") + ")$"
	if more := flag.Lookup("test.skip").Value.String(); more != "" {
		skip += "|" + more
	}
	flag.Set("test.skip", skip)
	os.Exit(m.Run())
}

type keyed struct {
	path string
	http.Transport
}

func (k *keyed) RoundTrip(r *http.Request) (*http.Response, error) {
	raw, err := os.ReadFile(k.path)
	if err != nil {
		return nil, err
	}
	address, key, _ := strings.Cut(string(raw), " ")
	k.Dial = func(string, string) (net.Conn, error) { return net.Dial("tcp4", address) }
	r.Header.Set("X-Pixel-Control", key)
	return k.Transport.RoundTrip(r)
}

func keepAlive(c *http.Client) { c.Transport.(*keyed).DisableKeepAlives = false }

func controlTransport(path string) http.RoundTripper {
	return &keyed{path: path, Transport: http.Transport{DisableKeepAlives: true}}
}

// Any account on the computer can reach a loopback port, so the secret decides.
func TestControlAsksForTheSecret(t *testing.T) {
	path := controlFolder(t) + `\c.sock`
	ln, folder, err := listenControl(path)
	if err != nil {
		t.Fatal(err)
	}
	defer folder.Close()
	server := &http.Server{Handler: controlKey(path, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))}
	go server.Serve(ln)
	defer server.Close()
	raw, err := os.ReadFile(path)
	address, key, _ := strings.Cut(string(raw), " ")
	if err != nil || len(key) < 32 {
		t.Fatal("no secret", err)
	}
	for sent, want := range map[string]int{"": 403, key[1:]: 403, key + "0": 403, strings.Repeat("0", len(key)): 403, key: 200} {
		r, _ := http.NewRequest("GET", "http://"+address+"/status", nil)
		r.Header.Set("X-Pixel-Control", sent)
		w, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		if w.Body.Close(); w.StatusCode != want {
			t.Errorf("secret of %d characters: %d", len(sent), w.StatusCode)
		}
	}
}

func TestDataStaysInTheUserFolder(t *testing.T) {
	home, _ := os.UserHomeDir()
	for folder, want := range map[string]bool{home + `\desk`: true, strings.ToUpper(home) + `\desk`: true, home: false, home + `2\desk`: false, `D:\desk`: false} {
		if inUserFolder(folder) != want {
			t.Error(folder, !want)
		}
	}
	// A link inside the folder does not make a place outside it private.
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("LocalAppData", "")
	home, _ = os.UserHomeDir()
	link := filepath.Join(home, "link")
	err := os.Symlink(t.TempDir(), link)
	if _, missing := os.Lstat(link); err != nil || missing != nil {
		t.Skip("this account cannot make links:", err)
	}
	if inUserFolder(filepath.Join(link, "desk")) || !inUserFolder(filepath.Join(home, "new", "desk")) {
		t.Error("judged a folder by its name")
	}
}
