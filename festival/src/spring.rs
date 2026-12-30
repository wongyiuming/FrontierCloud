//! Spring lantern festival. The display stands on a stepped lacquer table
//! with a brass moon gate, a leaping silk koi and two gourd lanterns.
use super::*;
mod display;
mod floral;
mod koi;
mod market;
pub(crate) use koi::spine;

const GOLDEN: u32 = 0xffbe53;
const BRASS: u32 = 0xb7601b;
const IVORY: u32 = 0xffe9ad;
const RUBY: u32 = 0xcc0915;
const LACQUER: u32 = 0x86111e;
const INK: u32 = 0x17101c;
const JADE: u32 = 0x066c69;

fn cubic(a: V, b: V, c: V, d: V, t: f32) -> V {
    let p = b.mix(c, t);
    a.mix(b, t).mix(p, t).mix(p.mix(c.mix(d, t), t), t)
}

// Sweep a round wire with a parallel-transport frame, including through
// near-vertical curls. Adjacent spans share rim vertices and normals.
fn tube(
    m: &mut Mesh,
    steps: usize,
    sides: usize,
    r1: f32,
    r2: f32,
    color: V,
    material: f32,
    path: impl Fn(f32) -> V,
) {
    let first = m.base();
    let mut n = Z;
    for i in 0..=steps {
        let t = i as f32 / steps as f32;
        let p = path(t);
        let axis = (path((t + 0.001).min(1.)) - path((t - 0.001).max(0.))).unit();
        if n.dot(axis).abs() > 0.998 {
            n = if axis.x.abs() < 0.9 { X } else { Y };
        }
        let b = axis.cross(n).unit();
        n = b.cross(axis);
        let radius = (1. - t) * r1 + t * r2;
        for j in 0..=sides {
            let u = j as f32 / sides as f32;
            let (sn, cs) = (u * TAU).sin_cos();
            let norm = n * cs + b * sn;
            m.point(p + norm * radius, norm, color, material, u, t);
        }
    }
    m.grid(first, sides, steps);
}

pub fn model(m: &mut Mesh) {
    m.stars(210);
    market::night(m);
    market::accents(m);
    market::school(m);
    display::gate(m);
    display::plinth(m);
    display::current(m);
    floral::arrangement(m);
    display::knot(m, v(-0.696, 3.32, -0.35), 0.452);
    display::palace(m, v(0.661, 2.89, -0.3), v(0.661, 4.09, -0.56), 0.512);
    display::palace(m, v(1.745, 2.87, -0.28), v(1.745, 3.85, -0.56), 0.327);
    display::gourd(m, v(-2.465, -2.86, 0.88), 0.59, true);
    display::gourd(m, v(2.452, -2.86, 1.11), 0.462, false);
    koi::lantern(m);
}
