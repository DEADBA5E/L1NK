//! DEADL1NK on Android: the phone's screen shows every deck on the Pro DJ
//! Link — player number, track title and artist, cover art, tempo, beat, play
//! state and on air. The decks are read in-process by `prodjlink` (read only:
//! nothing is ever sent that controls a deck). No keyboard, no sidecar.
//!
//! Built for the phone (`--target aarch64-linux-android`) this is the whole
//! app. On a host, `deck` and `ui` compile, so the deck logic is unit-tested
//! here and the same UI is rendered off-screen for pictures (crates/shot).

#[cfg(target_os = "android")]
mod input;
#[cfg(target_os = "android")]
mod paint;

pub mod deck;
pub mod ui;

#[cfg(target_os = "android")]
use android_activity::input::InputEvent;
#[cfg(target_os = "android")]
use android_activity::{AndroidApp, InputStatus, MainEvent, PollEvent, WindowManagerFlags};
#[cfg(target_os = "android")]
use ndk::native_window::NativeWindow;
#[cfg(target_os = "android")]
use paint::Painter;
#[cfg(target_os = "android")]
use raw_window_handle::{
    AndroidDisplayHandle, AndroidNdkWindowHandle, RawDisplayHandle, RawWindowHandle,
};
#[cfg(target_os = "android")]
use std::collections::HashMap;
#[cfg(target_os = "android")]
use std::sync::Arc;
#[cfg(target_os = "android")]
use std::time::{Duration, Instant};

/// A window the app presents to: the phone's own screen.
#[cfg(target_os = "android")]
struct Screen {
    config: wgpu::SurfaceConfiguration,
    surface: wgpu::Surface<'static>,
    _window: NativeWindow,
}

#[cfg(target_os = "android")]
fn surface_on(
    instance: &wgpu::Instance,
    window: &NativeWindow,
) -> anyhow::Result<wgpu::Surface<'static>> {
    let raw = RawWindowHandle::AndroidNdk(AndroidNdkWindowHandle::new(window.ptr().cast()));
    Ok(unsafe {
        instance.create_surface_unsafe(wgpu::SurfaceTargetUnsafe::RawHandle {
            raw_display_handle: Some(RawDisplayHandle::Android(AndroidDisplayHandle::new())),
            raw_window_handle: raw,
        })
    }?)
}

#[cfg(target_os = "android")]
impl Screen {
    fn new(
        instance: &wgpu::Instance,
        adapter: &wgpu::Adapter,
        device: &wgpu::Device,
        window: NativeWindow,
        size: (u32, u32),
    ) -> anyhow::Result<Self> {
        let surface = surface_on(instance, &window)?;
        let caps = surface.get_capabilities(adapter);
        anyhow::ensure!(
            !caps.formats.is_empty(),
            "the GPU can't present to this window"
        );
        let format = caps
            .formats
            .iter()
            .copied()
            .find(|f| f.remove_srgb_suffix() == *f)
            .unwrap_or(caps.formats[0]);
        let present_mode = if caps.present_modes.contains(&wgpu::PresentMode::Mailbox) {
            wgpu::PresentMode::Mailbox
        } else {
            wgpu::PresentMode::Fifo
        };
        let config = wgpu::SurfaceConfiguration {
            usage: wgpu::TextureUsages::RENDER_ATTACHMENT,
            format,
            width: size.0.max(1),
            height: size.1.max(1),
            present_mode,
            desired_maximum_frame_latency: 2,
            alpha_mode: caps.alpha_modes[0],
            view_formats: vec![],
            color_space: Default::default(),
        };
        surface.configure(device, &config);
        Ok(Self {
            config,
            surface,
            _window: window,
        })
    }

    fn resize(&mut self, device: &wgpu::Device, size: (u32, u32)) {
        if size != (self.config.width, self.config.height) && size.0 > 0 && size.1 > 0 {
            (self.config.width, self.config.height) = size;
            self.surface.configure(device, &self.config);
        }
    }

    fn frame(&self, device: &wgpu::Device) -> Option<wgpu::SurfaceTexture> {
        match self.surface.get_current_texture() {
            wgpu::CurrentSurfaceTexture::Success(t)
            | wgpu::CurrentSurfaceTexture::Suboptimal(t) => Some(t),
            _ => {
                self.surface.configure(device, &self.config);
                None
            }
        }
    }
}

/// The GPU the whole app draws with.
#[cfg(target_os = "android")]
struct Gpu {
    adapter: wgpu::Adapter,
    device: wgpu::Device,
    queue: wgpu::Queue,
}

#[cfg(target_os = "android")]
fn gpu() -> anyhow::Result<(wgpu::Instance, Gpu)> {
    let instance = wgpu::Instance::new(wgpu::InstanceDescriptor {
        backends: wgpu::Backends::VULKAN | wgpu::Backends::GL,
        ..wgpu::InstanceDescriptor::new_without_display_handle()
    });
    let adapter = pollster::block_on(instance.request_adapter(&wgpu::RequestAdapterOptions {
        power_preference: wgpu::PowerPreference::LowPower,
        compatible_surface: None,
        force_fallback_adapter: false,
        apply_limit_buckets: false,
    }))?;
    let (device, queue) = pollster::block_on(adapter.request_device(&wgpu::DeviceDescriptor {
        label: Some("deadl1nk"),
        required_features: wgpu::Features::empty(),
        required_limits: adapter.limits(),
        ..Default::default()
    }))?;
    Ok((
        instance,
        Gpu {
            adapter,
            device,
            queue,
        },
    ))
}

#[cfg(target_os = "android")]
struct Host {
    app: AndroidApp,
    egui: egui::Context,
    events: Vec<egui::Event>,
    finger: Option<i32>,
    instance: wgpu::Instance,
    gpu: Gpu,
    screen: Option<Screen>,
    painter: Option<Painter>,
    link: Option<Arc<prodjlink::Link>>,
    art: HashMap<String, egui::TextureId>,
    start: Instant,
    window: bool,
}

#[cfg(target_os = "android")]
impl Host {
    fn scale(&self) -> f32 {
        (self.app.config().density().unwrap_or(420) as f32 / 160.0).clamp(1.0, 4.0)
    }

    fn windows(&mut self) {
        let device = &self.gpu.device;
        match (self.window, &mut self.screen, self.app.native_window()) {
            (true, None, Some(window)) => {
                let size = (window.width() as u32, window.height() as u32);
                match Screen::new(&self.instance, &self.gpu.adapter, device, window, size) {
                    Ok(screen) => {
                        if self
                            .painter
                            .as_ref()
                            .is_none_or(|p| p.format() != screen.config.format)
                        {
                            self.painter = Some(Painter::new(device, screen.config.format));
                            // ! A new painter has none of egui's textures, so egui must send them all again.
                            self.egui = egui::Context::default();
                            self.art.clear();
                        }
                        self.screen = Some(screen);
                    }
                    Err(e) => eprintln!("deadl1nk: the droid screen: {e:#}"),
                }
            }
            (true, Some(screen), Some(window)) => {
                screen.resize(device, (window.width() as u32, window.height() as u32));
            }
            (false, _, _) | (_, _, None) => self.screen = None,
        }
    }

    fn input(&mut self) {
        let scale = self.scale();
        let Ok(mut events) = self.app.input_events_iter() else {
            return;
        };
        while events.next(|event| match event {
            InputEvent::MotionEvent(motion) => {
                input::touch(motion, scale, &mut self.finger, &mut self.events);
                InputStatus::Handled
            }
            // Back would leave the app: it does nothing here.
            InputEvent::KeyEvent(key)
                if key.key_code() == android_activity::input::Keycode::Back =>
            {
                InputStatus::Handled
            }
            _ => InputStatus::Unhandled,
        }) {}
    }

    /// Decode the cover art of any deck that has none cached yet.
    fn art(&mut self, key: &str) {
        if key.is_empty() || self.art.contains_key(key) {
            return;
        }
        let Some(link) = &self.link else { return };
        let Some(bytes) = link.art(key) else {
            return;
        };
        let Ok(img) = image::load_from_memory(&bytes) else {
            return;
        };
        let rgba = img.to_rgba8();
        let (w, h) = rgba.dimensions();
        let color = egui::ColorImage::from_rgba_unmultiplied(
            [w as usize, h as usize],
            rgba.as_raw(),
        );
        let id = self
            .egui
            .load_texture(
                format!("art-{key}"),
                color,
                egui::TextureOptions::LINEAR,
            )
            .id();
        self.art.insert(key.to_string(), id);
    }

    fn frame(&mut self) -> anyhow::Result<()> {
        let scale = self.scale();
        let snap = self.link.as_ref().map(|l| l.snapshot());
        let views = snap.as_ref().map(deck::views).unwrap_or_default();
        let joined = self.link.as_ref().map(|l| l.joined());
        let link_state = match joined {
            None => ui::LinkState::Offline,
            Some(j) => match j.number {
                Some(n) => ui::LinkState::On(n),
                None => ui::LinkState::Joining,
            },
        };

        // Decode any new art before the pass, so the closure only reads.
        for key in views.iter().map(|d| d.art.clone()).collect::<Vec<_>>() {
            self.art(&key);
        }

        let Some(screen) = &self.screen else {
            self.events.clear();
            return Ok(());
        };
        let painter = self.painter.as_mut().ok_or_else(|| anyhow::anyhow!("no painter"))?;
        let Some(tex) = screen.frame(&self.gpu.device) else {
            self.events.clear();
            return Ok(());
        };

        let size = [screen.config.width, screen.config.height];
        let content = self.app.content_rect();
        let inset = egui::Rect::from_min_max(
            egui::pos2(content.left as f32 / scale, content.top as f32 / scale),
            egui::pos2(content.right as f32 / scale, content.bottom as f32 / scale),
        );
        let full = egui::Rect::from_min_size(
            egui::Pos2::ZERO,
            egui::vec2(size[0] as f32 / scale, size[1] as f32 / scale),
        );
        let now = self.start.elapsed().as_secs_f64();
        let mut raw = egui::RawInput {
            screen_rect: Some(if inset.is_positive() {
                inset.intersect(full)
            } else {
                full
            }),
            time: Some(now),
            events: std::mem::take(&mut self.events),
            ..Default::default()
        };
        raw.viewports
            .entry(egui::ViewportId::ROOT)
            .or_default()
            .native_pixels_per_point = Some(scale);

        let art = &self.art;
        let out = self.egui.run_pass(raw, |ctx| {
            ctx.root_ui(|ui| ui::draw(ui, &views, link_state, art));
        });
        let jobs = self.egui.tessellate(out.shapes, out.pixels_per_point);
        let device = &self.gpu.device;
        let queue = &self.gpu.queue;
        let mut enc = device.create_command_encoder(&Default::default());
        painter.paint(
            device,
            queue,
            &mut enc,
            &tex.texture.create_view(&Default::default()),
            size,
            out.pixels_per_point,
            &jobs,
            &out.textures_delta,
        );
        queue.submit([enc.finish()]);
        queue.present(tex);
        Ok(())
    }
}

#[cfg(target_os = "android")]
#[unsafe(no_mangle)]
fn android_main(app: AndroidApp) {
    let code = match run(&app) {
        Ok(()) => 0,
        Err(e) => {
            eprintln!("deadl1nk: {e:#}");
            1
        }
    };
    std::process::exit(code);
}

#[cfg(target_os = "android")]
fn run(app: &AndroidApp) -> anyhow::Result<()> {
    app.set_window_flags(
        WindowManagerFlags::KEEP_SCREEN_ON | WindowManagerFlags::FULLSCREEN,
        WindowManagerFlags::empty(),
    );
    let (instance, gpu) = gpu()?;
    let name = std::env::var("DEADL1NK_NAME").unwrap_or_else(|_| "DEADL1NK".into());
    let link = match prodjlink::Link::spawn(&name) {
        Ok(link) => Some(Arc::new(link)),
        Err(e) => {
            eprintln!("deadl1nk: can't join the link: {e}");
            None
        }
    };
    let mut host = Host {
        app: app.clone(),
        egui: egui::Context::default(),
        events: vec![],
        finger: None,
        instance,
        gpu,
        screen: None,
        painter: None,
        link,
        art: HashMap::new(),
        start: Instant::now(),
        window: false,
    };
    loop {
        let mut quit = false;
        app.poll_events(Some(Duration::from_millis(16)), |event| {
            if let PollEvent::Main(event) = event {
                match event {
                    MainEvent::InitWindow { .. } => host.window = true,
                    MainEvent::TerminateWindow { .. } => {
                        host.window = false;
                        host.screen = None;
                    }
                    MainEvent::Destroy => quit = true,
                    _ => {}
                }
            }
        });
        if quit {
            return Ok(());
        }
        host.windows();
        host.input();
        host.frame()?;
    }
}
