pub use std::f32::consts::{PI, TAU};
use std::ops::{Add, Mul, Neg, Sub};

#[derive(Copy, Clone, Debug, Default)]
#[repr(C)]
pub struct V {
    pub x: f32,
    pub y: f32,
    pub z: f32,
}
pub const X: V = v(1., 0., 0.);
pub const Y: V = v(0., 1., 0.);
pub const Z: V = v(0., 0., 1.);
pub const fn v(x: f32, y: f32, z: f32) -> V {
    V { x, y, z }
}
pub fn polar(a: f32) -> V {
    v(a.cos(), 0., a.sin())
}
pub fn face(a: f32) -> V {
    v(a.cos(), a.sin(), 0.)
}
impl V {
    pub fn dot(self, b: V) -> f32 {
        self.x * b.x + self.y * b.y + self.z * b.z
    }
    pub fn cross(self, b: V) -> V {
        v(
            self.y * b.z - self.z * b.y,
            self.z * b.x - self.x * b.z,
            self.x * b.y - self.y * b.x,
        )
    }
    pub fn length(self) -> f32 {
        self.dot(self).sqrt()
    }
    pub fn unit(self) -> V {
        self * (1. / self.length().max(0.000001))
    }
    pub fn mix(self, b: V, t: f32) -> V {
        self + (b - self) * t
    }
    pub fn scale(self, b: V) -> V {
        v(self.x * b.x, self.y * b.y, self.z * b.z)
    }
}
impl Add for V {
    type Output = V;
    fn add(self, b: V) -> V {
        v(self.x + b.x, self.y + b.y, self.z + b.z)
    }
}
impl Sub for V {
    type Output = V;
    fn sub(self, b: V) -> V {
        v(self.x - b.x, self.y - b.y, self.z - b.z)
    }
}
impl Mul<f32> for V {
    type Output = V;
    fn mul(self, b: f32) -> V {
        v(self.x * b, self.y * b, self.z * b)
    }
}
impl Neg for V {
    type Output = V;
    fn neg(self) -> V {
        self * (-1.)
    }
}

pub fn rgb(x: u32) -> V {
    v((x >> 16) as f32, ((x >> 8) & 255) as f32, (x & 255) as f32) * (1. / 255.)
}
pub const MATTE: f32 = 0.;
pub const GOLD: f32 = 1.;
pub const LAMP: f32 = 2.;
pub const GLASS: f32 = 3.;
#[cfg(feature = "christmas")]
pub const PINE: f32 = 4.;
pub const SILK: f32 = 5.;
#[cfg(feature = "spring")]
pub const SCALE: f32 = 6.;
pub const HALO: f32 = 7.;
pub const STAR: f32 = 8.;
pub const WOOD: f32 = 9.;
#[cfg(feature = "spring")]
pub const PAPER: f32 = 10.;
#[cfg(feature = "christmas")]
pub const VELVET: f32 = 11.;
#[cfg(feature = "spring")]
pub const FIN: f32 = 12.;

#[repr(C)]
pub struct Vertex {
    pub p: V,
    pub n: V,
    color: V,
    mat: f32,
    u: f32,
    v: f32,
    motion: f32,
    param: f32,
}

impl Vertex {
    pub fn billboard(&self) -> bool {
        self.mat == HALO || self.mat == STAR || matches!(self.mat as u32, 13 | 15 | 16)
    }
    pub fn fixed(&self) -> bool {
        self.motion == 0.
    }
}

pub struct Mesh {
    pub vertices: Vec<Vertex>,
    pub indices: Vec<u32>,
    pub motion: f32,
    pub phase: f32,
    seed: u32,
}

impl Mesh {
    pub fn new() -> Self {
        Self {
            vertices: Vec::with_capacity(if cfg!(feature = "spring") {
                370000
            } else {
                250000
            }),
            indices: Vec::with_capacity(if cfg!(feature = "spring") {
                1520000
            } else {
                400000
            }),
            motion: 0.,
            phase: 0.,
            seed: 18788771,
        }
    }
    pub fn random(&mut self) -> f32 {
        self.seed ^= self.seed << 13;
        self.seed ^= self.seed >> 17;
        self.seed ^= self.seed << 5;
        ((self.seed >> 8) as f32) * (1. / 16777216.)
    }
    pub fn rand(&mut self, a: f32, b: f32) -> f32 {
        a + (b - a) * self.random()
    }
    pub fn anim(&mut self, id: u8, param: f32) {
        self.motion = id as f32;
        self.phase = param;
    }
    pub fn base(&self) -> u32 {
        self.vertices.len() as u32
    }
    pub fn point(&mut self, p: V, n: V, c: V, mat: f32, u: f32, w: f32) {
        self.vertices.push(Vertex {
            p,
            n,
            color: c,
            mat,
            u,
            v: w,
            motion: self.motion,
            param: self.phase,
        });
    }
    pub fn tri(&mut self, a: V, b: V, c: V, color: V, mat: f32) {
        let n = (b - a).cross(c - a).unit();
        let i = self.base();
        self.point(a, n, color, mat, 0., 0.);
        self.point(b, n, color, mat, 1., 0.);
        self.point(c, n, color, mat, 0.5, 1.);
        self.indices.extend_from_slice(&[i, i + 1, i + 2]);
    }
    pub fn quad(&mut self, a: V, b: V, c: V, d: V, color: V, mat: f32) {
        let n = (b - a).cross(d - a).unit();
        let i = self.base();
        self.point(a, n, color, mat, 0., 0.);
        self.point(b, n, color, mat, 1., 0.);
        self.point(c, n, color, mat, 1., 1.);
        self.point(d, n, color, mat, 0., 1.);
        self.indices
            .extend_from_slice(&[i, i + 1, i + 2, i, i + 2, i + 3]);
    }
    pub fn grid(&mut self, start: u32, w: usize, h: usize) {
        let stride = w as u32 + 1;
        for y in 0..h {
            for x in 0..w {
                let i = start + y as u32 * stride + x as u32;
                self.indices.extend_from_slice(&[
                    i,
                    i + 1,
                    i + stride + 1,
                    i,
                    i + stride + 1,
                    i + stride,
                ]);
            }
        }
    }
    pub fn panel(&mut self, p: V, x: V, y: V, c: V, material: f32) {
        self.quad(p - x - y, p + x - y, p + x + y, p - x + y, c, material)
    }
    #[cfg(feature = "spring")]
    pub fn cuboid(&mut self, p: V, s: V, c: V, mat: f32) {
        let (a, b, d) = (X * s.x, Y * s.y, Z * s.z);
        for k in [1., -1.] {
            self.panel(p + d * k, a * k, b, c, mat);
            self.panel(p + a * k, d * (-k), b, c * 0.81, mat);
            self.panel(p + b * k, a, d * (-k), c * (0.9 + 0.1 * k), mat);
        }
    }
    pub fn orb(&mut self, p: V, r: V, c: V, mat: f32, cols: usize) {
        let rows = (cols / 2).max(3);
        let start = self.base();
        for j in 0..=rows {
            let w = j as f32 / rows as f32;
            let b = PI * (w - 0.5);
            for i in 0..=cols {
                let u = i as f32 / cols as f32;
                let n = polar(u * TAU) * b.cos() + Y * b.sin();
                self.point(p + n.scale(r), n, c, mat, u, w);
            }
        }
        self.grid(start, cols, rows);
    }
    pub fn ball(&mut self, p: V, r: f32, c: V, mat: f32, cols: usize) {
        self.orb(p, v(r, r, r), c, mat, cols);
    }
    pub fn rod(&mut self, a: V, b: V, r: f32, col: V, mat: f32) {
        self.frustum(a, b, r, r, col, mat, 5);
    }
    pub fn frustum(&mut self, a: V, b: V, ra: f32, rb: f32, c: V, mat: f32, count: usize) {
        let dir = (b - a).unit();
        let x = dir.cross(if dir.y.abs() > 0.95 { X } else { Y }).unit();
        let z = x.cross(dir);
        let start = self.base();
        for (p, r, k) in [(a, ra, 0.), (b, rb, 1.)] {
            for i in 0..=count {
                let u = i as f32 / count as f32;
                let (sn, cs) = (TAU * u).sin_cos();
                let n = x * sn + z * cs;
                self.point(p + n * r, n, c, mat, u, k);
            }
        }
        self.grid(start, count, 1);
    }
    pub fn ring(&mut self, center: V, x: V, y: V, thick: f32, col: V, mat: f32, count: usize) {
        let mut prev = center + x;
        for i in 1..=count {
            let (sn, cs) = (i as f32 * TAU / count as f32).sin_cos();
            let next = center + x * cs + y * sn;
            self.rod(prev, next, thick, col, mat);
            prev = next;
        }
    }
    pub fn light(&mut self, p: V, r: f32, col: V) {
        self.flare(p, r, col, HALO);
    }
    pub fn glint(&mut self, p: V, r: f32, col: V) {
        self.flare(p, r, col, STAR);
    }
    fn flare(&mut self, p: V, r: f32, col: V, mat: f32) {
        self.panel(p, X * r, Y * r, col, mat);
        if self.motion == 2. || self.motion == 3. {
            for a in self.vertices.iter_mut().rev().take(4) {
                a.n = v(r, r, 0.);
            }
        }
    }
    pub fn stars(&mut self, amount: usize) {
        for _ in 0..amount {
            let p = v(self.rand(-32., 32.), self.rand(-3., 21.), -29.);
            let radius = self.rand(0.035, 0.17);
            let t = self.random();
            self.anim(1, t * TAU);
            self.glint(p, radius, rgb(0xb0cafe).mix(rgb(0xffeac2), t));
        }
        self.anim(0, 0.);
    }
}
