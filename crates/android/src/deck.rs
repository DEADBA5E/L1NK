//! The deck view: one deck's display fields, built from a `prodjlink`
//! snapshot. Pure (no Android, no egui), so it is unit-tested on any host.

use prodjlink::Snapshot;

/// One deck, shaped for the screen.
#[derive(Debug, Clone, PartialEq, Default)]
pub struct DeckView {
    pub player: u8,
    pub title: String,
    pub artist: String,
    pub album: String,
    /// Tempo as it sounds: the track's at the deck's pitch.
    pub bpm: f64,
    /// The track's own tempo.
    pub track_bpm: f64,
    /// The beat the playhead is in, 1 the first; 0 unknown.
    pub beat: u32,
    pub beat_in_bar: u8,
    pub playing: bool,
    pub on_air: bool,
    pub master: bool,
    pub sync: bool,
    /// The slot the track is on, as L1NK names it ("CD", "SD", "USB", "rekordbox").
    pub slot: String,
    /// Key of the cover art; empty when none.
    pub art: String,
    /// Whether a track is loaded at all.
    pub has_track: bool,
}

impl DeckView {
    /// The play state as a word the screen shows.
    pub fn play_state(&self) -> &'static str {
        if !self.has_track {
            "empty"
        } else if self.playing {
            "playing"
        } else {
            "cued"
        }
    }

    /// The tempo to show: the deck's as it sounds, else the track's own.
    pub fn tempo(&self) -> f64 {
        if self.bpm > 0.0 {
            self.bpm
        } else {
            self.track_bpm
        }
    }
}

fn slot_word(slot: u8) -> String {
    match slot {
        0 => String::new(),
        1 => "CD".into(),
        2 => "SD".into(),
        3 => "USB".into(),
        4 => "rekordbox".into(),
        other => format!("slot {other}"),
    }
}

/// The decks from a snapshot, one view per deck, in player order.
pub fn views(snap: &Snapshot) -> Vec<DeckView> {
    let mut out: Vec<DeckView> = snap
        .decks
        .iter()
        .map(|d| DeckView {
            player: d.player,
            title: d.track.as_ref().map_or(String::new(), |t| t.title.clone()),
            artist: d.track.as_ref().map_or(String::new(), |t| t.artist.clone()),
            album: d.track.as_ref().map_or(String::new(), |t| t.album.clone()),
            bpm: d.bpm,
            track_bpm: d.track_bpm,
            beat: d.beat,
            beat_in_bar: d.beat_in_bar,
            playing: d.playing,
            on_air: d.on_air,
            master: d.master,
            sync: d.sync,
            slot: slot_word(d.slot),
            art: d.art.clone(),
            has_track: d.track_id != 0,
        })
        .collect();
    out.sort_by_key(|d| d.player);
    out
}

#[cfg(test)]
mod tests {
    use super::*;
    use prodjlink::{Deck, Track};
    use std::sync::Arc;

    fn deck(player: u8) -> Deck {
        Deck {
            player,
            ..Deck::default()
        }
    }

    #[test]
    fn an_empty_deck_reads_empty() {
        let snap = Snapshot {
            decks: vec![deck(2)],
            focus: 0,
        };
        let v = views(&snap);
        assert_eq!(v.len(), 1);
        assert_eq!(v[0].player, 2);
        assert_eq!(v[0].play_state(), "empty");
        assert_eq!(v[0].title, "");
        assert!(!v[0].has_track);
        assert_eq!(v[0].tempo(), 0.0);
    }

    #[test]
    fn a_loaded_playing_deck_reads_its_track() {
        let mut d = deck(1);
        d.track_id = 665;
        d.playing = true;
        d.on_air = true;
        d.master = true;
        d.bpm = 126.0;
        d.track_bpm = 126.0;
        d.beat = 34;
        d.beat_in_bar = 2;
        d.slot = 3;
        d.art = "abc".into();
        d.track = Some(Arc::new(Track {
            title: "Go".into(),
            artist: "Noah".into(),
            album: "Link".into(),
            ..Track::default()
        }));
        let snap = Snapshot {
            decks: vec![d],
            focus: 1,
        };
        let v = views(&snap);
        assert_eq!(v[0].play_state(), "playing");
        assert_eq!(v[0].title, "Go");
        assert_eq!(v[0].artist, "Noah");
        assert_eq!(v[0].album, "Link");
        assert_eq!(v[0].slot, "USB");
        assert_eq!(v[0].tempo(), 126.0);
        assert!(v[0].on_air && v[0].master && v[0].playing);
        assert_eq!(v[0].beat, 34);
        assert_eq!(v[0].beat_in_bar, 2);
        assert_eq!(v[0].art, "abc");
    }

    #[test]
    fn a_loaded_deck_that_is_not_playing_reads_cued() {
        let mut d = deck(3);
        d.track_id = 7;
        let snap = Snapshot {
            decks: vec![d],
            focus: 0,
        };
        assert_eq!(views(&snap)[0].play_state(), "cued");
    }

    #[test]
    fn a_deck_with_no_playing_tempo_falls_back_to_the_track_bpm() {
        let mut d = deck(4);
        d.track_id = 9;
        d.track_bpm = 120.5;
        let snap = Snapshot {
            decks: vec![d],
            focus: 0,
        };
        assert_eq!(views(&snap)[0].tempo(), 120.5);
    }

    #[test]
    fn decks_are_sorted_by_player_number() {
        let snap = Snapshot {
            decks: vec![deck(4), deck(1), deck(3)],
            focus: 0,
        };
        let players: Vec<u8> = views(&snap).iter().map(|d| d.player).collect();
        assert_eq!(players, vec![1, 3, 4]);
    }
}
