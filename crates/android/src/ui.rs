//! The one screen, shared with a desktop build that renders it for pictures:
//! a header, then every deck — stacked in portrait, side by side in landscape.
//! No keyboard anywhere.

use crate::deck::DeckView;
use egui::{Color32, RichText, Sense, TextureId, Ui, vec2};
use std::collections::HashMap;

/// Where the link stands, for the header.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum LinkState {
    /// No link at all (the network could not be joined).
    Offline,
    /// A link is up but holds no device number yet.
    Joining,
    /// On the link as this device number.
    On(u8),
}

pub fn draw(
    ui: &mut Ui,
    views: &[DeckView],
    link: LinkState,
    art: &HashMap<String, TextureId>,
) {
    let screen = ui.max_rect();
    let landscape = screen.width() > screen.height();
    ui.horizontal(|ui| {
        ui.heading("DEADL1NK");
        ui.separator();
        match link {
            LinkState::On(number) => {
                ui.label(format!("device {number}"));
            }
            LinkState::Joining => {
                ui.label("joining the link…");
            }
            LinkState::Offline => {
                ui.label("no network");
            }
        }
    });
    ui.separator();
    if views.is_empty() {
        ui.centered_and_justified(|ui| {
            ui.label("No decks heard yet. Put this phone on the players' network.");
        });
        return;
    }
    if landscape {
        ui.columns(views.len(), |cols| {
            for (i, v) in views.iter().enumerate() {
                deck_card(&mut cols[i], v, art.get(&v.art).copied());
            }
        });
    } else {
        for v in views {
            deck_card(ui, v, art.get(&v.art).copied());
            ui.separator();
        }
    }
}

fn deck_card(ui: &mut Ui, v: &DeckView, art: Option<TextureId>) {
    ui.vertical(|ui| {
        ui.horizontal(|ui| {
            ui.heading(RichText::new(v.player.to_string()).size(28.0).strong());
            if v.on_air {
                ui.label(
                    RichText::new("ON AIR")
                        .color(Color32::from_rgb(0, 200, 120))
                        .strong(),
                );
            }
            if v.master {
                ui.label(
                    RichText::new("MASTER")
                        .color(Color32::from_rgb(230, 180, 40))
                        .strong(),
                );
            }
            if v.sync {
                ui.label(
                    RichText::new("SYNC")
                        .color(Color32::from_rgb(90, 160, 255))
                        .strong(),
                );
            }
        });
        ui.horizontal(|ui| {
            match art {
                Some(id) => {
                    ui.image((id, vec2(120.0, 120.0)));
                }
                None => {
                    let (rect, _) = ui.allocate_exact_size(vec2(120.0, 120.0), Sense::hover());
                    ui.painter().rect_filled(rect, 4.0, Color32::from_gray(18));
                }
            }
            ui.vertical(|ui| {
                let title = if v.title.is_empty() { "—" } else { v.title.as_str() };
                ui.label(RichText::new(title).size(20.0).strong());
                if !v.artist.is_empty() {
                    ui.label(RichText::new(v.artist.as_str()).size(16.0));
                }
                if !v.album.is_empty() {
                    ui.label(RichText::new(v.album.as_str()).size(14.0).weak());
                }
            });
        });
        ui.horizontal(|ui| {
            let tempo = if v.tempo() > 0.0 {
                format!("{:.1} BPM", v.tempo())
            } else {
                "— BPM".into()
            };
            ui.label(tempo);
            ui.separator();
            ui.label(format!("beat {}", v.beat));
            if v.beat_in_bar != 0 {
                ui.label(format!("·{}", v.beat_in_bar));
            }
            ui.separator();
            ui.label(v.play_state());
            if !v.slot.is_empty() {
                ui.separator();
                ui.label(v.slot.as_str());
            }
        });
    });
}
