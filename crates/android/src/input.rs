//! Android touches as egui events: the first finger is the pointer, every
//! finger is a touch (so egui sees pinches).

use android_activity::input::{MotionAction, MotionEvent};
use egui::{Event, PointerButton, Pos2, TouchDeviceId, TouchId, TouchPhase};

pub fn touch(
    motion: &MotionEvent<'_>,
    scale: f32,
    primary: &mut Option<i32>,
    out: &mut Vec<Event>,
) {
    let action = motion.action();
    let acting = motion.pointer_index();
    for (i, p) in motion.pointers().enumerate() {
        let phase = match action {
            MotionAction::Down => TouchPhase::Start,
            MotionAction::PointerDown if i == acting => TouchPhase::Start,
            MotionAction::Up => TouchPhase::End,
            MotionAction::PointerUp if i == acting => TouchPhase::End,
            MotionAction::Cancel => TouchPhase::Cancel,
            MotionAction::Move | MotionAction::PointerDown | MotionAction::PointerUp => {
                TouchPhase::Move
            }
            _ => continue,
        };
        let pos = Pos2::new(p.x() / scale, p.y() / scale);
        let id = p.pointer_id();
        out.push(Event::Touch {
            device_id: TouchDeviceId(0),
            id: TouchId(id as u64),
            phase,
            pos,
            force: None,
        });
        if primary.is_none() && phase == TouchPhase::Start {
            *primary = Some(id);
        }
        if *primary != Some(id) {
            continue;
        }
        match phase {
            TouchPhase::Start => {
                out.push(Event::PointerMoved(pos));
                out.push(Event::PointerButton {
                    pos,
                    button: PointerButton::Primary,
                    pressed: true,
                    modifiers: Default::default(),
                });
            }
            TouchPhase::Move => out.push(Event::PointerMoved(pos)),
            TouchPhase::End | TouchPhase::Cancel => {
                out.push(Event::PointerButton {
                    pos,
                    button: PointerButton::Primary,
                    pressed: false,
                    modifiers: Default::default(),
                });
                out.push(Event::PointerGone);
                *primary = None;
            }
        }
    }
}
