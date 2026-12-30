//! Renders the DEADL1NK egui UI (the same `ui::draw` the phone runs) into PNGs
//! with a small CPU rasterizer — no GPU, no window, deterministic on any host.

use deadl1nk::deck::DeckView;
use deadl1nk::ui::{self, LinkState};
use std::collections::HashMap;

fn gradient((r, g, b): (u8, u8, u8)) -> egui::ColorImage {
    let (w, h) = (240usize, 240usize);
    let mut px = vec![0u8; w * h * 4];
    for y in 0..h {
        for x in 0..w {
            let t = (x + y) as f32 / (w + h) as f32;
            let i = (y * w + x) * 4;
            px[i] = (r as f32 * (1.0 - t)) as u8;
            px[i + 1] = (g as f32 * t) as u8;
            px[i + 2] = b as u8;
            px[i + 3] = 255;
        }
    }
    egui::ColorImage::from_rgba_unmultiplied([w, h], &px)
}

fn deck(
    player: u8,
    title: &str,
    artist: &str,
    bpm: f64,
    beat: u32,
    beat_in_bar: u8,
    playing: bool,
    on_air: bool,
    master: bool,
    sync: bool,
    slot: &str,
    art: &str,
) -> DeckView {
    DeckView {
        player,
        title: title.into(),
        artist: artist.into(),
        album: String::new(),
        bpm,
        track_bpm: bpm,
        beat,
        beat_in_bar,
        playing,
        on_air,
        master,
        sync,
        slot: slot.into(),
        art: art.into(),
        has_track: true,
    }
}

fn fake_decks() -> Vec<DeckView> {
    vec![
        deck(1, "Go", "Noah Zoschke", 126.0, 34, 2, true, true, true, false, "USB", "art1"),
        deck(2, "Ocean Drive", "Duke Dumont", 122.0, 12, 4, true, false, false, true, "rekordbox", "art2"),
        DeckView {
            player: 3,
            ..DeckView::default()
        },
    ]
}

fn edge(a: (f32, f32), b: (f32, f32), p: (f32, f32)) -> f32 {
    (p.0 - a.0) * (b.1 - a.1) - (p.1 - a.1) * (b.0 - a.0)
}

/// Rasterize one triangle into the premultiplied RGBA buffer.
#[allow(clippy::too_many_arguments)]
fn tri(
    buf: &mut [[u8; 4]],
    w: usize,
    h: usize,
    v: [&egui::epaint::Vertex; 3],
    tw: usize,
    th: usize,
    tex: &[egui::Color32],
    cx0: i32,
    cy0: i32,
    cx1: i32,
    cy1: i32,
    scale: f32,
) {
    let p = |v: &egui::epaint::Vertex| (v.pos.x * scale, v.pos.y * scale);
    let (p0, p1, p2) = (p(v[0]), p(v[1]), p(v[2]));

    let minx = (p0.0.min(p1.0).min(p2.0)).floor().max(cx0 as f32) as i32;
    let maxx = (p0.0.max(p1.0).max(p2.0)).ceil().min((cx1 - 1) as f32) as i32;
    let miny = (p0.1.min(p1.1).min(p2.1)).floor().max(cy0 as f32) as i32;
    let maxy = (p0.1.max(p1.1).max(p2.1)).ceil().min((cy1 - 1) as f32) as i32;
    if maxx < minx || maxy < miny {
        return;
    }

    for py in miny..=maxy {
        for px in minx..=maxx {
            let pt = (px as f32 + 0.5, py as f32 + 0.5);
            let e0 = edge(p1, p2, pt);
            let e1 = edge(p2, p0, pt);
            let e2 = edge(p0, p1, pt);
            let inside = (e0 >= 0.0 && e1 >= 0.0 && e2 >= 0.0)
                || (e0 <= 0.0 && e1 <= 0.0 && e2 <= 0.0);
            if !inside {
                continue;
            }
            let sum = e0 + e1 + e2;
            if sum.abs() < 1e-9 {
                continue;
            }
            let (w0, w1, w2) = (e0 / sum, e1 / sum, e2 / sum);

            let u = w0 * v[0].uv.x + w1 * v[1].uv.x + w2 * v[2].uv.x;
            let uv = w0 * v[0].uv.y + w1 * v[1].uv.y + w2 * v[2].uv.y;
            let cr = w0 * v[0].color.r() as f32 + w1 * v[1].color.r() as f32 + w2 * v[2].color.r() as f32;
            let cg = w0 * v[0].color.g() as f32 + w1 * v[1].color.g() as f32 + w2 * v[2].color.g() as f32;
            let cb = w0 * v[0].color.b() as f32 + w1 * v[1].color.b() as f32 + w2 * v[2].color.b() as f32;
            let ca = w0 * v[0].color.a() as f32 + w1 * v[1].color.a() as f32 + w2 * v[2].color.a() as f32;

            let tx = (u * tw as f32).floor().clamp(0.0, tw as f32 - 1.0) as usize;
            let ty = (uv * th as f32).floor().clamp(0.0, th as f32 - 1.0) as usize;
            let tp = tex[ty * tw + tx];

            // fragment = interpolated vertex color * texture (both premultiplied)
            let sr = cr / 255.0 * (tp.r() as f32 / 255.0);
            let sg = cg / 255.0 * (tp.g() as f32 / 255.0);
            let sb = cb / 255.0 * (tp.b() as f32 / 255.0);
            let sa = ca / 255.0 * (tp.a() as f32 / 255.0);

            // premultiplied "over"
            let idx = py as usize * w + px as usize;
            let d = buf[idx];
            let (dr, dg, db, da) = (
                d[0] as f32 / 255.0,
                d[1] as f32 / 255.0,
                d[2] as f32 / 255.0,
                d[3] as f32 / 255.0,
            );
            let out = [
                (sr + dr * (1.0 - sa)) * 255.0,
                (sg + dg * (1.0 - sa)) * 255.0,
                (sb + db * (1.0 - sa)) * 255.0,
                (sa + da * (1.0 - sa)) * 255.0,
            ];
            buf[idx] = [
                out[0].round().clamp(0.0, 255.0) as u8,
                out[1].round().clamp(0.0, 255.0) as u8,
                out[2].round().clamp(0.0, 255.0) as u8,
                out[3].round().clamp(0.0, 255.0) as u8,
            ];
        }
    }
}

fn render(points: (u32, u32), scale: f32, landscape: bool, path: &str) -> anyhow::Result<()> {
    let ctx = egui::Context::default();
    let mut raw = egui::RawInput {
        screen_rect: Some(egui::Rect::from_min_size(
            egui::Pos2::ZERO,
            egui::vec2(points.0 as f32, points.1 as f32),
        )),
        ..Default::default()
    };
    raw.viewports
        .entry(egui::ViewportId::ROOT)
        .or_default()
        .native_pixels_per_point = Some(scale);

    let mut art = HashMap::new();
    for (key, color) in [("art1", (0, 200, 120)), ("art2", (90, 160, 255))] {
        let id = ctx
            .load_texture(format!("art-{key}"), gradient(color), egui::TextureOptions::LINEAR)
            .id();
        art.insert(key.to_string(), id);
    }

    let views = fake_decks();
    let out = ctx.run_pass(raw, |ctx| {
        ctx.root_ui(|ui| ui::draw(ui, &views, LinkState::On(17), &art));
    });
    let jobs = ctx.tessellate(out.shapes, out.pixels_per_point);
    let tris: usize = jobs
        .iter()
        .filter_map(|j| match &j.primitive {
            egui::epaint::Primitive::Mesh(m) => Some(m.indices.len() / 3),
            _ => None,
        })
        .sum();
    eprintln!("jobs: {} triangles: {} scale: {}", jobs.len(), tris, out.pixels_per_point);

    let mut textures: HashMap<egui::TextureId, (usize, usize, Vec<egui::Color32>)> = HashMap::new();
    for (id, deltas) in &out.textures_delta.set {
        for d in deltas {
            let egui::ImageData::Color(img) = &d.image;
            let [w, h] = img.resolution();
            textures.insert(*id, (w, h, img.pixels().to_vec()));
        }
    }

    let (w, h) = ((points.0 as f32 * scale) as usize, (points.1 as f32 * scale) as usize);
    let mut buf: Vec<[u8; 4]> = vec![[7, 9, 12, 255]; w * h];
    let start = std::time::Instant::now();

    for job in &jobs {
        let egui::epaint::Primitive::Mesh(mesh) = &job.primitive else {
            continue;
        };
        let Some((tw, th, tex)) = textures.get(&mesh.texture_id) else {
            continue;
        };
        let c = job.clip_rect;
        let cx0 = (c.min.x * scale).floor().max(0.0) as i32;
        let cy0 = (c.min.y * scale).floor().max(0.0) as i32;
        let cx1 = ((c.max.x * scale).ceil() as i32).min(w as i32);
        let cy1 = ((c.max.y * scale).ceil() as i32).min(h as i32);
        for t in mesh.indices.chunks_exact(3) {
            let vs = [
                &mesh.vertices[t[0] as usize],
                &mesh.vertices[t[1] as usize],
                &mesh.vertices[t[2] as usize],
            ];
            tri(&mut buf, w, h, vs, *tw, *th, tex, cx0, cy0, cx1, cy1, scale);
        }
    }

    eprintln!("rasterized {} triangles in {:?}", tris, start.elapsed());

    // Unmultiply into straight RGBA for the PNG.
    let mut out_px = Vec::with_capacity(w * h * 4);
    for p in &buf {
        let a = p[3] as f32 / 255.0;
        let un = |c: u8| if a > 0.0 { (c as f32 / a).round().clamp(0.0, 255.0) as u8 } else { 0 };
        out_px.extend_from_slice(&[un(p[0]), un(p[1]), un(p[2]), p[3]]);
    }
    image::RgbaImage::from_raw(w as u32, h as u32, out_px)
        .ok_or_else(|| anyhow::anyhow!("bad buffer size"))?
        .save(path)?;
    let _ = landscape;
    Ok(())
}

fn main() -> anyhow::Result<()> {
    let out = std::env::args().nth(1).unwrap_or_else(|| ".".into());
    std::fs::create_dir_all(&out)?;
    render((480, 854), 2.0, false, &format!("{out}/portrait.png"))?;
    render((854, 480), 2.0, true, &format!("{out}/landscape.png"))?;
    eprintln!("wrote {out}/portrait.png and {out}/landscape.png");
    Ok(())
}
