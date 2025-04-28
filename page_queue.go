// Copyright 2023 The ostui Authors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"text/template"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"ser1.net/ostui/logger"
	"ser1.net/ostui/mpvplayer"
	"ser1.net/ostui/subsonic"
)

// columns: star, title, artist, duration
const queueDataColumns = 4
const starIcon = "♥"

// data for rendering queue table
type queueData struct {
	tview.TableContentReadOnly

	// our copy of the queue
	playerQueue mpvplayer.PlayerQueue
	// we also need to know which elements are starred
	starIDList map[string]struct{}
}

var _ tview.TableContent = (*queueData)(nil)

// QueuePage presents the queue
type QueuePage struct {
	Root *tview.Flex

	queueList *tview.Table
	queueData queueData

	infoFlex *tview.Flex
	songInfo *tview.TextView
	lyrics   *tview.TextView
	coverArt *tview.Image

	currentLyrics subsonic.StructuredLyrics

	// external refs
	ui     *UI
	logger logger.LoggerInterface

	songInfoTemplate *template.Template

	coverArtCache Cache[image.Image]
	lyricsCache   Cache[[]subsonic.StructuredLyrics]
}

var ostuiLogo image.Image

// init sets up the default image used for songs for which the server provides
// no cover art.
func init() {
	var err error
	ostuiLogo, err = png.Decode(bytes.NewReader(_ostuiLogo))
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v", err)
		osExit(1)
	}
}

func (ui *UI) createQueuePage() *QueuePage {
	tmpl := template.New("song info").Funcs(template.FuncMap{
		"formatTime": func(i int) string {
			return (time.Duration(i) * time.Second).String()
		},
	})
	songInfoTemplate, err := tmpl.Parse(songInfoTemplateString)
	if err != nil {
		ui.logger.PrintError("createQueuePage", err)
	}
	queuePage := QueuePage{
		ui:               ui,
		logger:           ui.logger,
		songInfoTemplate: songInfoTemplate,
	}

	// main table
	queuePage.queueList = tview.NewTable().
		SetSelectable(true, false). // rows selectable
		SetSelectedStyle(tcell.StyleDefault.Background(tcell.ColorLightGray).Foreground(tcell.ColorBlack))
	queuePage.queueList.Box.
		SetTitle(" queue ").
		SetTitleAlign(tview.AlignLeft).
		SetBorder(true)
	queuePage.queueList.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyDelete || event.Rune() == 'd' {
			queuePage.handleDeleteFromQueue()
		} else {
			switch event.Rune() {
			case 'y':
				queuePage.handleToggleStar()
			case 'j':
				queuePage.moveSongDown()
			case 'k':
				queuePage.moveSongUp()
			case 's':
				// FIXME (B) verify saving works -- it doesn't look like it's working properly. Gonic: "subsonic error code 50: you aren't allowed update that user's playlist"
				if len(queuePage.queueData.playerQueue) == 0 {
					queuePage.logger.Print("no items in queue to save")
					return nil
				}
				queuePage.ui.ShowSelectPlaylist()
			case 'S':
				queuePage.shuffle()
			case 'l':
				go func() {
					playQueue, err := queuePage.ui.connection.LoadPlayQueue()
					if err != nil {
						queuePage.logger.Printf("unable to load play queue from server: %s", err)
						return
					}
					queuePage.queueList.Clear()
					queuePage.queueData.Clear()
					if playQueue.Entries != nil {
						for _, ent := range playQueue.Entries {
							ui.addSongToQueue(ent)
						}
						ui.queuePage.UpdateQueue()
						if err := ui.player.Play(); err != nil {
							queuePage.logger.Printf("error playing: %s", err)
						}
						_ = ui.player.Pause()
						for {
							if seekable, err := ui.player.IsSeekable(); err == nil && seekable {
								break
							}
							time.Sleep(100 * time.Millisecond)
						}
						if err = ui.player.Seek(playQueue.Position); err != nil {
							queuePage.logger.Printf("unable to seek to position %s: %s", time.Duration(playQueue.Position)*time.Second, err)
						}
					}
				}()
			case 'i':
				if queuePage.Root.GetItemCount() == 2 {
					queuePage.Root.RemoveItem(queuePage.infoFlex)
				} else {
					queuePage.Root.AddItem(queuePage.infoFlex, 0, 1, false)
				}
			default:
				return event
			}
		}

		return nil
	})

	// Song info
	queuePage.songInfo = tview.NewTextView()
	queuePage.songInfo.SetDynamicColors(true).SetScrollable(true)
	queuePage.songInfo.SetMouseCapture(func(action tview.MouseAction, _ *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
		return action, nil
	})

	serverHasLyrics := ui.connection.HasOpenSubsonicExtension("songLyrics")
	if serverHasLyrics {
		queuePage.lyrics = tview.NewTextView()
		queuePage.lyrics.SetBorder(true)
		queuePage.lyrics.SetTitle(" lyrics ")
		queuePage.lyrics.SetTitleAlign(tview.AlignCenter)
		queuePage.lyrics.SetDynamicColors(true).SetScrollable(true)
		queuePage.lyrics.SetWrap(true)
		queuePage.lyrics.SetWordWrap(true)
		queuePage.lyrics.SetTextAlign(tview.AlignCenter)
		queuePage.lyrics.SetBorderPadding(1, 1, 1, 1)
	}

	queuePage.queueList.SetSelectionChangedFunc(queuePage.changeSelection)

	queuePage.coverArt = tview.NewImage()
	queuePage.coverArt.SetImage(ostuiLogo)

	queuePage.infoFlex = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(queuePage.songInfo, 0, 1, false)
	if serverHasLyrics {
		queuePage.infoFlex.AddItem(queuePage.lyrics, 0, 1, false)
	}
	queuePage.infoFlex.AddItem(queuePage.coverArt, 0, 1, false)
	queuePage.infoFlex.SetBorder(true)
	queuePage.infoFlex.SetTitle(" song info ")

	// flex wrapper
	queuePage.Root = tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(queuePage.queueList, 0, 2, true).
		AddItem(queuePage.infoFlex, 0, 1, false)

	// private data
	queuePage.queueData = queueData{
		starIDList: ui.starIDList,
	}

	coverArtLru := NewLRU(100)
	queuePage.coverArtCache = NewCache(
		// zero value
		ostuiLogo,
		// function that loads assets; can be slow
		ui.connection.GetCoverArt,
		// function that gets called when the actual asset is loaded
		func(imgId string, img image.Image) {
			row, _ := queuePage.queueList.GetSelection()
			// If nothing is selected, set the image to the logo
			if row >= len(queuePage.queueData.playerQueue) || row < 0 {
				ui.app.QueueUpdate(func() {
					queuePage.coverArt.SetImage(ostuiLogo)
				})
				return
			}
			// If the fetched asset isn't the asset for the current song,
			// just skip it.
			currentSong := queuePage.queueData.playerQueue[row]
			if currentSong.CoverArtId != imgId {
				return
			}
			// Otherwise, the asset is for the current song, so update it
			ui.app.QueueUpdate(func() {
				queuePage.coverArt.SetImage(img)
			})
		},
		coverArtLru.Touch,
		ui.logger,
	)

	lyricsLru := NewLRU(100)
	queuePage.lyricsCache = NewCache(
		// zero value
		[]subsonic.StructuredLyrics{},
		// function that loads assets; can be slow
		func(id string) ([]subsonic.StructuredLyrics, error) {
			sl, err := ui.connection.GetLyricsBySongId(id)
			if err != nil {
				return []subsonic.StructuredLyrics{}, err
			}
			return sl, nil
		},
		// function that gets called when the actual asset is loaded
		func(id string, lyrics []subsonic.StructuredLyrics) {
			// Make sure we clear out old lyrics
			queuePage.currentLyrics = subsonic.StructuredLyrics{
				Lines: make([]subsonic.LyricsLine, 0),
			}
			// Do nothing if there are no lyrics
			if len(lyrics) == 0 {
				return
			}
			row, _ := queuePage.queueList.GetSelection()
			// Bounds check
			if row >= len(queuePage.queueData.playerQueue) {
				return
			}
			currentSong := queuePage.queueData.playerQueue[row]
			// If the fetched lyrics isn't for the current song,
			// just skip it.
			if currentSong.Id != id {
				return
			}
			// Otherwise, the asset is for the current song, so update it
			queuePage.currentLyrics = lyrics[0]
			ui.app.Draw()
		},
		lyricsLru.Touch,
		ui.logger,
	)

	return &queuePage
}

func (q *QueuePage) changeSelection(row, column int) {
	q.songInfo.Clear()
	if row >= len(q.queueData.playerQueue) || row < 0 || column < 0 {
		q.coverArt.SetImage(ostuiLogo)
		return
	}
	currentSong := q.queueData.playerQueue[row]
	art := ostuiLogo
	if currentSong.CoverArtId != "" {
		art = q.coverArtCache.Get(currentSong.CoverArtId)
	}
	q.coverArt.SetImage(art)
	lyrics := q.lyricsCache.Get(currentSong.Id)
	if len(lyrics) > 0 {
		q.currentLyrics = lyrics[0]
	}
	_ = q.songInfoTemplate.Execute(q.songInfo, currentSong)
}

// UpdateQueue updates the queue
func (q *QueuePage) UpdateQueue() {
	q.updateQueue()
}

func (q *QueuePage) getSelectedItem() (index int, err error) {
	index, _ = q.queueList.GetSelection()
	if index < 0 {
		err = errors.New("invalid index")
		return
	}
	return
}

// button handler
func (q *QueuePage) handleDeleteFromQueue() {
	currentIndex, err := q.getSelectedItem()
	if err != nil {
		return
	}

	// remove the item from the queue
	q.ui.player.DeleteQueueItem(currentIndex)
	q.updateQueue()
}

// button handler
func (q *QueuePage) handleToggleStar() {
	starIDList := q.queueData.starIDList

	currentIndex, err := q.getSelectedItem()
	if err != nil {
		q.logger.PrintError("handleToggleStar", err)
		return
	}

	entity, err := q.ui.player.GetQueueItem(currentIndex)
	if err != nil {
		q.logger.PrintError("handleToggleStar", err)
		return
	}

	// If the song is already in the star list, remove it
	_, remove := starIDList[entity.Id]

	// update on server
	if _, err = q.ui.connection.ToggleStar(entity.Id, starIDList); err != nil {
		q.ui.showMessageBox("ToggleStar failed")
		return // fail, assume not toggled
	}

	if remove {
		delete(starIDList, entity.Id)
	} else {
		starIDList[entity.Id] = struct{}{}
	}

	q.ui.browserPage.UpdateStars()
}

// re-read queue data from mpvplayer which is the authoritative source for the queue
func (q *QueuePage) updateQueue() {
	queueWasEmpty := len(q.queueData.playerQueue) == 0

	// tell tview table to update its data
	q.queueData.playerQueue = q.ui.player.GetQueueCopy()
	q.queueList.SetContent(&q.queueData)

	// by default we're scrolled down after initially adding rows, fix this
	if queueWasEmpty {
		q.queueList.ScrollToBeginning()
	}

	q.queueList.Box.SetTitle(fmt.Sprintf(" queue (%d) ", q.queueList.GetRowCount()))
	r, c := q.queueList.GetSelection()
	q.changeSelection(r, c)
}

// moveSongUp moves the currently selected song up in the queue
// If the selected song isn't the third or higher, this is a NOP
// and no error is reported.
func (q *QueuePage) moveSongUp() {
	if len(q.queueData.playerQueue) == 0 {
		return
	}

	currentIndex, column := q.queueList.GetSelection()
	if currentIndex < 0 || column < 0 {
		q.logger.Printf("moveSongUp: invalid selection (%d, %d)", currentIndex, column)
		return
	}

	if currentIndex == 0 {
		return
	}

	if currentIndex == 1 {
		// An error here won't affect re-arranging the queue.
		_ = q.ui.player.Stop()
	}

	// remove the item from the queue
	q.ui.player.MoveSongUp(currentIndex)
	q.queueList.Select(currentIndex-1, column)
	q.updateQueue()
}

// moveSongUp moves the currently selected song up in the queue
// If the selected song is not the second-to-the-last or lower, this is a NOP,
// and no error is reported
func (q *QueuePage) moveSongDown() {
	queueLen := len(q.queueData.playerQueue)
	if queueLen == 0 {
		return
	}

	currentIndex, column := q.queueList.GetSelection()
	if currentIndex < 0 || column < 0 {
		q.logger.Printf("moveSongDown: invalid selection (%d, %d)", currentIndex, column)
		return
	}

	if currentIndex == 0 {
		// An error here won't affect re-arranging the queue.
		_ = q.ui.player.Stop()
	}

	if currentIndex > queueLen-2 {
		q.logger.Printf("moveSongDown: can't move last song")
		return
	}

	// remove the item from the queue
	q.ui.player.MoveSongDown(currentIndex)
	q.queueList.Select(currentIndex+1, column)
	q.updateQueue()
}

// saveQueue persists the current queue as a playlist. It presents the user
// with a way of choosing the playlist name, and if a playlist with the
// same name already exists it requires the user to confirm that they
// want to overwrite the existing playlist.
//
// Errors are reported to the user and require confirmation to dismiss,
// and logged.
func (q *QueuePage) saveQueue(playlistName string) {
	// When updating an existing playlist, there are two options:
	// updatePlaylist, and createPlaylist. createPlaylist on an
	// existing playlist is a replace function.
	//
	// updatePlaylist is more surgical: it can selectively add and
	// remove songs, and update playlist attributes. It is more
	// network efficient than using createPlaylist to change an
	// existing playlist.  However, using it here would require
	// a more complex diffing algorithm, and much more code.
	// Consequently, this version of save() uses the more simple
	// brute-force approach of always using createPlaylist().
	songIDs := make([]string, len(q.queueData.playerQueue))
	for i, it := range q.queueData.playerQueue {
		songIDs[i] = it.Id
	}

	var playlistID string
	for _, p := range q.ui.playlistPage.playlists {
		if p.Name == playlistName {
			playlistID = string(p.Id)
			break
		}
	}
	var response subsonic.Playlist
	var err error
	if playlistID == "" {
		q.logger.Printf("Saving %d items to playlist %s", len(q.queueData.playerQueue), playlistName)
		response, err = q.ui.connection.CreatePlaylist("", playlistName, songIDs)
	} else {
		q.logger.Printf("Replacing playlist %s with %d", playlistID, len(q.queueData.playerQueue))
		response, err = q.ui.connection.CreatePlaylist(playlistID, "", songIDs)
	}
	if err != nil {
		message := fmt.Sprintf("Error saving queue: %s", err)
		q.ui.showMessageBox(message)
		q.logger.Print(message)
	} else {
		if playlistID != "" {
			for i, pl := range q.ui.playlistPage.playlists {
				if string(pl.Id) == playlistID {
					q.ui.playlistPage.playlists[i] = response
					break
				}
			}
		} else {
			q.ui.playlistPage.addPlaylist(response)
			q.ui.playlistPage.playlists = append(q.ui.playlistPage.playlists, response)
		}
		q.ui.playlistPage.handlePlaylistSelected(response)
	}
}

// shuffle randomly shuffles entries in the queue, updates it, and moves
// the selected-item to the new first entry.
func (q *QueuePage) shuffle() {
	if len(q.queueData.playerQueue) == 0 {
		return
	}

	// An error here won't affect re-arranging the queue.
	_ = q.ui.player.Stop()
	q.ui.player.Shuffle()

	q.queueList.Select(0, 0)
	q.updateQueue()
}

// queueData methods, used by tview to lazily render the table
func (q *queueData) GetCell(row, column int) *tview.TableCell {
	if row >= len(q.playerQueue) || column >= queueDataColumns || row < 0 || column < 0 {
		return nil
	}
	song := q.playerQueue[row]

	switch column {
	case 0: // star
		text := " "
		color := tcell.ColorDefault
		if _, starred := q.starIDList[song.Id]; starred {
			text = starIcon
			color = tcell.ColorRed
		}
		return &tview.TableCell{
			Text:        text,
			Color:       color,
			Expansion:   0,
			MaxWidth:    1,
			Transparent: true,
		}
	case 1: // title
		return &tview.TableCell{
			Text:        tview.Escape(song.Title),
			Expansion:   1,
			Transparent: true,
		}
	case 2: // artist
		return &tview.TableCell{
			Text:        tview.Escape(song.Artist),
			Expansion:   1,
			Transparent: true,
		}
	case 3: // duration
		mn, sec := iSecondsToMinAndSec(song.Duration)
		text := fmt.Sprintf("%3d:%02d", mn, sec)
		return &tview.TableCell{
			Text:        text,
			Align:       tview.AlignRight,
			Expansion:   0,
			MaxWidth:    6,
			Transparent: true,
		}
	}

	return nil
}

// Return the total number of rows in the table.
func (q *queueData) GetRowCount() int {
	return len(q.playerQueue)
}

// Return the total number of columns in the table.
func (q *queueData) GetColumnCount() int {
	return queueDataColumns
}

var songInfoTemplateString = `[blue::b]Title:[-:-:-:-] [green::i]{{.Title}}[-:-:-:-] [yellow::i]({{formatTime .Duration}})[-:-:-:-]
[blue::b]Artist:[-:-:-:-] [::i]{{.Artist}}[-:-:-:-]
[blue::b]Album:[-:-:-:-] [::i]{{.GetAlbum}}[-:-:-:-]
[blue::b]Disc:[-:-:-:-] [::i]{{.GetDiscNumber}}[-:-:-:-]  [blue::b]Track:[-:-:-:-] [::i]{{.GetTrackNumber}}[-:-:-:-]
[blue::b]Year:[-:-:-:-] [::i]{{.GetYear}}[-:-:-:-]  [blue::b]Genre[-:-:-] [::i]{{.GetGenre}}[-:-:-:-]
`

//go:embed docs/ostui_logo.png
var _ostuiLogo []byte
