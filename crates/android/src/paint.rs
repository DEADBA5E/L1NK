//! Drawing on the app's one GPU device: an egui painter for wgpu 31.
//! Colors stay in gamma space end to end (the surface is a plain unorm
//! format), which is what egui's blending expects.

use egui::epaint::{ImageDelta, Primitive, Vertex};
use egui::{ClippedPrimitive, TextureId, TexturesDelta};
use std::collections::HashMap;

const UI_SHADER: &str = r"
struct Screen { size: vec2f, pad: vec2f };
@group(0) @binding(0) var<uniform> screen: Screen;
@group(1) @binding(0) var t: texture_2d<f32>;
@group(1) @binding(1) var s: sampler;

struct V {
    @builtin(position) pos: vec4f,
    @location(0) uv: vec2f,
    @location(1) color: vec4f,
};

@vertex fn vs(@location(0) pos: vec2f, @location(1) uv: vec2f, @location(2) color: vec4f) -> V {
    var o: V;
    o.pos = vec4f(2.0 * pos.x / screen.size.x - 1.0, 1.0 - 2.0 * pos.y / screen.size.y, 0.0, 1.0);
    o.uv = uv;
    o.color = color;
    return o;
}

@fragment fn fs(v: V) -> @location(0) vec4f {
    return v.color * textureSample(t, s, v.uv);
}
";

fn texture_layout(device: &wgpu::Device) -> wgpu::BindGroupLayout {
    device.create_bind_group_layout(&wgpu::BindGroupLayoutDescriptor {
        label: Some("texture"),
        entries: &[
            wgpu::BindGroupLayoutEntry {
                binding: 0,
                visibility: wgpu::ShaderStages::FRAGMENT,
                ty: wgpu::BindingType::Texture {
                    sample_type: wgpu::TextureSampleType::Float { filterable: true },
                    view_dimension: wgpu::TextureViewDimension::D2,
                    multisampled: false,
                },
                count: None,
            },
            wgpu::BindGroupLayoutEntry {
                binding: 1,
                visibility: wgpu::ShaderStages::FRAGMENT,
                ty: wgpu::BindingType::Sampler(wgpu::SamplerBindingType::Filtering),
                count: None,
            },
        ],
    })
}

fn texture_bind(
    device: &wgpu::Device,
    layout: &wgpu::BindGroupLayout,
    view: &wgpu::TextureView,
    sampler: &wgpu::Sampler,
) -> wgpu::BindGroup {
    device.create_bind_group(&wgpu::BindGroupDescriptor {
        label: None,
        layout,
        entries: &[
            wgpu::BindGroupEntry {
                binding: 0,
                resource: wgpu::BindingResource::TextureView(view),
            },
            wgpu::BindGroupEntry {
                binding: 1,
                resource: wgpu::BindingResource::Sampler(sampler),
            },
        ],
    })
}

fn linear(device: &wgpu::Device) -> wgpu::Sampler {
    device.create_sampler(&wgpu::SamplerDescriptor {
        mag_filter: wgpu::FilterMode::Linear,
        min_filter: wgpu::FilterMode::Linear,
        ..Default::default()
    })
}

fn pass<'a>(
    enc: &'a mut wgpu::CommandEncoder,
    view: &wgpu::TextureView,
    load: wgpu::LoadOp<wgpu::Color>,
) -> wgpu::RenderPass<'a> {
    enc.begin_render_pass(&wgpu::RenderPassDescriptor {
        label: None,
        color_attachments: &[Some(wgpu::RenderPassColorAttachment {
            view,
            depth_slice: None,
            resolve_target: None,
            ops: wgpu::Operations {
                load,
                store: wgpu::StoreOp::Store,
            },
        })],
        depth_stencil_attachment: None,
        timestamp_writes: None,
        occlusion_query_set: None,
        multiview_mask: None,
    })
}

struct Draw {
    clip: [u32; 4],
    texture: TextureId,
    indices: std::ops::Range<u32>,
    base: i32,
}

/// egui's meshes drawn with wgpu.
pub struct Painter {
    format: wgpu::TextureFormat,
    pipeline: wgpu::RenderPipeline,
    screen: wgpu::Buffer,
    screen_bind: wgpu::BindGroup,
    layout: wgpu::BindGroupLayout,
    sampler: wgpu::Sampler,
    textures: HashMap<TextureId, (Option<wgpu::Texture>, wgpu::BindGroup)>,
    vertices: wgpu::Buffer,
    indices: wgpu::Buffer,
}

fn buffer(device: &wgpu::Device, usage: wgpu::BufferUsages, size: u64) -> wgpu::Buffer {
    device.create_buffer(&wgpu::BufferDescriptor {
        label: None,
        size,
        usage: usage | wgpu::BufferUsages::COPY_DST,
        mapped_at_creation: false,
    })
}

impl Painter {
    pub fn new(device: &wgpu::Device, format: wgpu::TextureFormat) -> Self {
        let module = device.create_shader_module(wgpu::ShaderModuleDescriptor {
            label: Some("ui"),
            source: wgpu::ShaderSource::Wgsl(UI_SHADER.into()),
        });
        let screen_layout = device.create_bind_group_layout(&wgpu::BindGroupLayoutDescriptor {
            label: Some("screen"),
            entries: &[wgpu::BindGroupLayoutEntry {
                binding: 0,
                visibility: wgpu::ShaderStages::VERTEX,
                ty: wgpu::BindingType::Buffer {
                    ty: wgpu::BufferBindingType::Uniform,
                    has_dynamic_offset: false,
                    min_binding_size: None,
                },
                count: None,
            }],
        });
        let layout = texture_layout(device);
        let screen = buffer(device, wgpu::BufferUsages::UNIFORM, 16);
        let screen_bind = device.create_bind_group(&wgpu::BindGroupDescriptor {
            label: None,
            layout: &screen_layout,
            entries: &[wgpu::BindGroupEntry {
                binding: 0,
                resource: screen.as_entire_binding(),
            }],
        });
        let pl = device.create_pipeline_layout(&wgpu::PipelineLayoutDescriptor {
            label: None,
            bind_group_layouts: &[Some(&screen_layout), Some(&layout)],
            immediate_size: 0,
        });
        let attributes = wgpu::vertex_attr_array![0 => Float32x2, 1 => Float32x2, 2 => Unorm8x4];
        let pipeline = device.create_render_pipeline(&wgpu::RenderPipelineDescriptor {
            label: Some("ui"),
            layout: Some(&pl),
            vertex: wgpu::VertexState {
                module: &module,
                entry_point: Some("vs"),
                compilation_options: Default::default(),
                buffers: &[Some(wgpu::VertexBufferLayout {
                    array_stride: size_of::<Vertex>() as u64,
                    step_mode: wgpu::VertexStepMode::Vertex,
                    attributes: &attributes,
                })],
            },
            primitive: Default::default(),
            depth_stencil: None,
            multisample: Default::default(),
            fragment: Some(wgpu::FragmentState {
                module: &module,
                entry_point: Some("fs"),
                compilation_options: Default::default(),
                targets: &[Some(wgpu::ColorTargetState {
                    format,
                    blend: Some(wgpu::BlendState::PREMULTIPLIED_ALPHA_BLENDING),
                    write_mask: wgpu::ColorWrites::ALL,
                })],
            }),
            multiview_mask: None,
            cache: None,
        });
        Self {
            format,
            pipeline,
            screen,
            screen_bind,
            layout,
            sampler: linear(device),
            textures: HashMap::new(),
            vertices: buffer(device, wgpu::BufferUsages::VERTEX, 1 << 16),
            indices: buffer(device, wgpu::BufferUsages::INDEX, 1 << 16),
        }
    }

    pub fn format(&self) -> wgpu::TextureFormat {
        self.format
    }

    fn set(&mut self, device: &wgpu::Device, queue: &wgpu::Queue, id: TextureId, delta: &ImageDelta) {
        let egui::ImageData::Color(image) = &delta.image;
        let [w, h] = image.resolution().map(|n| n as u32);
        let size = wgpu::Extent3d {
            width: w,
            height: h,
            depth_or_array_layers: 1,
        };
        let whole = delta.pos.is_none();
        if whole || !self.textures.contains_key(&id) {
            let texture = device.create_texture(&wgpu::TextureDescriptor {
                label: Some("ui"),
                size,
                mip_level_count: 1,
                sample_count: 1,
                dimension: wgpu::TextureDimension::D2,
                format: wgpu::TextureFormat::Rgba8Unorm,
                usage: wgpu::TextureUsages::TEXTURE_BINDING | wgpu::TextureUsages::COPY_DST,
                view_formats: &[],
                texture_binding_view_dimension: None,
            });
            let bind = texture_bind(
                device,
                &self.layout,
                &texture.create_view(&Default::default()),
                &self.sampler,
            );
            self.textures.insert(id, (Some(texture), bind));
        }
        let Some((Some(texture), _)) = self.textures.get(&id) else {
            return;
        };
        let [x, y] = delta.pos.unwrap_or([0, 0]).map(|n| n as u32);
        queue.write_texture(
            wgpu::TexelCopyTextureInfo {
                texture,
                mip_level: 0,
                origin: wgpu::Origin3d { x, y, z: 0 },
                aspect: wgpu::TextureAspect::All,
            },
            image.as_raw(),
            wgpu::TexelCopyBufferLayout {
                offset: 0,
                bytes_per_row: Some(w * 4),
                rows_per_image: None,
            },
            size,
        );
    }

    /// Draw one egui frame over `target`, which is `size` pixels.
    #[allow(clippy::too_many_arguments)]
    pub fn paint(
        &mut self,
        device: &wgpu::Device,
        queue: &wgpu::Queue,
        enc: &mut wgpu::CommandEncoder,
        target: &wgpu::TextureView,
        size: [u32; 2],
        scale: f32,
        jobs: &[ClippedPrimitive],
        textures: &TexturesDelta,
    ) {
        for (id, deltas) in &textures.set {
            for delta in deltas {
                self.set(device, queue, *id, delta);
            }
        }
        let (mut verts, mut idx, mut draws): (Vec<Vertex>, Vec<u32>, Vec<Draw>) =
            (vec![], vec![], vec![]);
        for job in jobs {
            let Primitive::Mesh(mesh) = &job.primitive else {
                continue;
            };
            let c = job.clip_rect;
            let x0 = ((c.min.x * scale).round().max(0.0) as u32).min(size[0]);
            let y0 = ((c.min.y * scale).round().max(0.0) as u32).min(size[1]);
            let x1 = ((c.max.x * scale).round().max(0.0) as u32).min(size[0]);
            let y1 = ((c.max.y * scale).round().max(0.0) as u32).min(size[1]);
            if x1 <= x0 || y1 <= y0 || mesh.indices.is_empty() {
                continue;
            }
            let start = idx.len() as u32;
            draws.push(Draw {
                clip: [x0, y0, x1 - x0, y1 - y0],
                texture: mesh.texture_id,
                indices: start..start + mesh.indices.len() as u32,
                base: verts.len() as i32,
            });
            verts.extend_from_slice(&mesh.vertices);
            idx.extend_from_slice(&mesh.indices);
        }
        let (vbytes, ibytes): (&[u8], &[u8]) =
            (bytemuck::cast_slice(&verts), bytemuck::cast_slice(&idx));
        if self.vertices.size() < vbytes.len() as u64 {
            self.vertices = buffer(
                device,
                wgpu::BufferUsages::VERTEX,
                (vbytes.len() as u64).next_power_of_two(),
            );
        }
        if self.indices.size() < ibytes.len() as u64 {
            self.indices = buffer(
                device,
                wgpu::BufferUsages::INDEX,
                (ibytes.len() as u64).next_power_of_two(),
            );
        }
        queue.write_buffer(&self.vertices, 0, vbytes);
        queue.write_buffer(&self.indices, 0, ibytes);
        queue.write_buffer(
            &self.screen,
            0,
            bytemuck::cast_slice(&[size[0] as f32 / scale, size[1] as f32 / scale, 0.0, 0.0]),
        );
        {
            let mut pass = pass(
                enc,
                target,
                wgpu::LoadOp::Clear(wgpu::Color {
                    r: 0.027,
                    g: 0.035,
                    b: 0.047,
                    a: 1.0,
                }),
            );
            pass.set_pipeline(&self.pipeline);
            pass.set_bind_group(0, &self.screen_bind, &[]);
            pass.set_vertex_buffer(0, self.vertices.slice(..));
            pass.set_index_buffer(self.indices.slice(..), wgpu::IndexFormat::Uint32);
            for d in &draws {
                let Some((_, bind)) = self.textures.get(&d.texture) else {
                    continue;
                };
                pass.set_scissor_rect(d.clip[0], d.clip[1], d.clip[2], d.clip[3]);
                pass.set_bind_group(1, bind, &[]);
                pass.draw_indexed(d.indices.clone(), d.base, 0..1);
            }
        }
        for id in &textures.free {
            self.textures.remove(id);
        }
    }
}
