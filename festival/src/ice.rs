//! A cut crystal fir on a frozen fjord.
use super::*;

const ICE: f32 = 20.;
const DISTANT: f32 = 14.;
const SILVER: u32 = 0xe6f5ff;
const CYAN: u32 = 0x71dfff;
const LILAC: u32 = 0xc4acff;
const PEARL: u32 = 0xffe5b8;
const BASE: f32 = -3.18;

// Two pyramids sharing a diamond girdle. Split the vertices at every edge
// so adjacent facets reflect different parts of the sky as the tree turns.
fn crystal(m: &mut Mesh, a: V, b: V, across: V, width: f32, tint: V) {
    let axis = (b - a).unit();
    let normal = axis.cross(across).unit();
    let side = normal.cross(axis) * width;
    let height = normal * (width * 0.76);
    let middle = a.mix(b, 0.43);
    let facets = [side, height, -side, -height];
    for i in 0..4 {
        let p = middle + facets[i];
        let q = middle + facets[(i + 1) % 4];
        let col = tint * [1., 0.79, 0.59, 0.87][i];
        m.tri(a, q, p, col * 0.71, ICE);
        m.tri(p, q, b, col, ICE);
    }
}

fn sparkle(m: &mut Mesh, p: V, radius: f32, tint: V) {
    let phase = m.rand(0., TAU);
    m.anim(3, phase);
    m.glint(p, radius, tint);
    m.light(p, radius * 1.68, tint * 0.36);
    m.anim(2, 0.);
}

// The spine curves down from the trunk, then turns up at the very tip.
// Each branch has a dark fluted keel and five pairs of fern-like sprays.
fn bough(m: &mut Mesh, angle: f32, y: f32, r: f32, spread: f32) -> V {
    let dir = polar(angle);
    let side = Y.cross(dir);
    let scale = 0.27 + r * 0.31;
    let lean = m.rand(-0.14, 0.14) * spread;
    let point = |t: f32| {
        let dip = (0.88 * r + 0.2) * (1. - t).powf(1.8) + 0.094 * r * (t.powi(8) - 1.);
        dir * (t * r) + Y * (y + dip) + side * (lean * t * t)
    };
    let section = |t: f32| {
        let p = point(t);
        let taper = 1. - t.powi(8);
        let w = side * (0.84 * spread * t * taper);
        let h = Y * (0.17 * scale * taper);
        [p + w, p + h, p - w, p - h]
    };
    let tip = point(1.);
    let deep = rgb(0x18528d).mix(rgb(0x5355b5), m.random());
    let mut ring = section(0.035);
    for t in [0.26, 0.48, 0.67, 0.82, 0.93, 1.] {
        let next = section(t);
        let col = deep.mix(rgb(CYAN), 0.84 * t * t);
        for i in 0..4 {
            let j = (i + 1) % 4;
            let face = col * [1.08, 0.85, 0.49, 0.62][i];
            m.tri(ring[i], ring[j], next[i], face, ICE);
            if t < 1. {
                m.tri(ring[j], next[j], next[i], face * 1.16, ICE);
            }
        }
        ring = next;
    }
    let frost = rgb(0x74d6ff).mix(rgb(LILAC), m.rand(0., 0.88));
    for t in [0.24, 0.41, 0.56, 0.69, 0.81] {
        let end = t + (0.36 - t * 0.23);
        for s in [-1., 1.] {
            let tangent = side * s;
            let start = point(t) + Y * (0.065 * scale);
            let reach = spread * (0.78 + t * 0.47);
            let last = point(end)
                + tangent * (reach * m.rand(0.85, 1.12))
                + Y * (scale * m.rand(0.09, 0.26));
            let shade = deep.mix(frost, 0.35 + 0.64 * t);
            let size = (last - start).length();
            crystal(m, start, last, tangent, size * 0.16, shade);
            let wing = Y.cross(last - start).unit();
            for u in [0.39, 0.64] {
                if r < 1. && u < 0.5 {
                    continue;
                }
                let base = start.mix(last, u);
                for fork in [-1., 1.] {
                    let apex = base
                        + (last - start) * (0.54 - 0.31 * u)
                        + wing * (fork * size * 0.21)
                        + Y * (size * m.rand(0.11, 0.26));
                    let color = shade.mix(rgb(SILVER), m.rand(0.13, 0.62));
                    crystal(m, base, apex, wing, size * 0.068, color);
                }
            }
            let flash = m.rand(0.026, 0.077) * scale;
            m.anim(3, angle + 3. * s + 7. * t);
            m.light(last, flash, rgb(SILVER) * 0.85);
            m.anim(2, 0.);
        }
    }
    sparkle(m, tip, 0.13 * scale, rgb(SILVER));
    tip
}

fn ornament(m: &mut Mesh, anchor: V, size: f32, color: V) {
    let cap = anchor - Y * (size * 0.83);
    let center = cap - Y * (size * 1.09);
    m.rod(anchor, cap, size * 0.042, rgb(SILVER), GOLD);
    m.frustum(
        center + Y * (size * 0.93),
        cap,
        size * 0.29,
        size * 0.2,
        rgb(PEARL),
        GOLD,
        8,
    );
    m.ball(center, size, color, GLASS, 16);
    m.ring(
        center,
        X * size,
        Z * size,
        size * 0.043,
        rgb(SILVER),
        GOLD,
        12,
    );
    let dir = v(anchor.x, 0., anchor.z).unit();
    sparkle(m, center + (dir * 0.9 + Y * 0.48) * size, size, rgb(PEARL));
}

// A pair of fine chains droops between every other pair of tips. Attach
// each end to its actual branch, including the small deviations in angle.
fn festoon(m: &mut Mesh, a: V, b: V, scale: f32) {
    for sag in [0.24, 0.33] {
        let mut prev = a;
        for i in 1..=16 {
            let u = i as f32 / 16.;
            let p = a.mix(b, u) - Y * (4. * u * (1. - u) * sag * scale);
            m.rod(prev, p, 0.008 * scale, rgb(SILVER), GOLD);
            prev = p;
            if i % 2 == 1 {
                let tint = rgb(if sag < 0.3 { PEARL } else { CYAN });
                m.anim(3, u * 4. + p.x);
                m.light(p, scale * 0.068, tint);
                m.anim(2, 0.);
                m.ball(p, 0.016 * scale, tint, LAMP, 5);
            }
        }
    }
}

fn fir(m: &mut Mesh) {
    m.anim(2, 0.);
    m.frustum(Y * BASE, Y * 2.95, 0.23, 0.03, rgb(0x5682c9), GLASS, 12);
    // Tip height, radius and number of boughs in each whorl.
    let tiers = [
        (-2.39, 2.38, 18),
        (-1.54, 2.05, 16),
        (-0.76, 1.76, 16),
        (-0.05, 1.46, 14),
        (0.59, 1.19, 12),
        (1.16, 0.94, 12),
        (1.65, 0.71, 10),
        (2.07, 0.50, 8),
        (2.42, 0.31, 6),
    ];
    for (layer, (y, radius, count)) in tiers.into_iter().enumerate() {
        let scale = 0.27 + radius * 0.31;
        let spread = radius * PI / count as f32;
        let mut tips = Vec::with_capacity(count);
        for i in 0..count {
            let angle = layer as f32 * 2.4 + (i as f32 + m.rand(-0.06, 0.06)) * TAU / count as f32;
            let height = y + m.rand(-0.075, 0.075) * scale;
            let reach = radius * m.rand(0.96, 1.04);
            tips.push(bough(m, angle, height, reach, spread));
        }
        for (i, &p) in tips.iter().enumerate() {
            if i % 2 == 0 && layer < 7 {
                let col = [0x6a6bea, SILVER, 0x30b5e0, PEARL, 0xa991ff][(layer + i / 2) % 5];
                let r = m.rand(0.095, 0.147) * scale;
                ornament(m, p, r, rgb(col));
                if layer % 2 == 0 {
                    festoon(m, p, tips[(i + 2) % count], scale);
                }
            } else {
                let tip = p - Y * (m.rand(0.19, 0.43) * scale);
                crystal(m, p, tip, X, 0.05 * scale, rgb(CYAN));
                sparkle(m, tip, 0.1 * scale, rgb(CYAN));
            }
        }
    }
}

// Two intersecting snowflakes share the vertical ray so the crown still
// reads as a star when either plane turns edge-on.
fn crown(m: &mut Mesh) {
    let center = Y * 3.36;
    for (plane, right) in [X, Z].into_iter().enumerate() {
        for i in 0..6 {
            let (sn, cs) = (i as f32 * TAU / 6.).sin_cos();
            let ray = right * sn + Y * cs;
            let side = right * cs - Y * sn;
            let tip = center + ray * 0.59;
            if plane == 0 || i % 3 != 0 {
                crystal(m, center, tip, side, 0.053, rgb(SILVER));
                sparkle(m, tip, 0.17, rgb(SILVER));
            }
            for sign in [1., -1.] {
                let fork = center + ray * 0.435 + side * (0.129 * sign);
                crystal(m, center + ray * 0.303, fork, side, 0.026, rgb(CYAN));
                let seam = center + ray * 0.19 + side * (0.108 * sign);
                m.rod(center + ray * 0.12, seam, 0.011, rgb(PEARL), LAMP);
                m.rod(seam, center + ray * 0.275, 0.011, rgb(PEARL), LAMP);
            }
        }
    }
    m.ball(center, 0.134, rgb(PEARL), LAMP, 14);
    m.anim(1, 0.43);
    let light = center + Z * 0.64;
    m.light(light, 1.19, rgb(0x7586ff) * 0.58);
    m.light(light, 0.48, rgb(PEARL) * 0.95);
    m.glint(light, 0.79, rgb(SILVER) * 0.58);
}

fn plinth(m: &mut Mesh) {
    m.anim(2, 0.);
    let center = Y * BASE;
    let outer = 2.79;
    let mut last = X;
    for i in 1..=72 {
        let dir = polar(TAU * i as f32 / 72.);
        let p = center + last * outer;
        let q = center + dir * outer;
        let a = center + last * 2.65 - Y * 0.21;
        let b = center + dir * 2.65 - Y * 0.21;
        let c = center + last * 2.43 + Y * 0.07;
        let d = center + dir * 2.43 + Y * 0.07;
        let rim = rgb(0x4d99f2).mix(rgb(LILAC), m.rand(0., 0.62));
        m.tri(p, a, b, rim * 0.69, ICE);
        m.tri(p, b, q, rim, ICE);
        m.tri(p, q, d, rim, ICE);
        m.tri(p, d, c, rim * 0.85, ICE);
        m.tri(c, d, center + Y * 0.07, rgb(0x385f9e), GLASS);
        m.rod(a, b, 0.012, rgb(CYAN), LAMP);
        m.rod(c, d, 0.014, rgb(SILVER), GOLD);
        if i % 3 == 0 {
            sparkle(m, q + dir * 0.027, 0.17, rgb(SILVER));
        }
        last = dir;
    }
    // Clusters of uneven crystals emerge from the ice around the trunk.
    for i in 0..16 {
        let dir = polar((i as f32 + 0.25) * TAU / 16.);
        let side = Y.cross(dir);
        let foot = center + dir * m.rand(1.56, 2.08) + Y * 0.04;
        for j in -2..=2 {
            let step = side * j as f32;
            let length = m.rand(0.32, 0.68);
            let start = foot + step * 0.061;
            let end = start + (Y + dir * 0.39 + step * 0.34).unit() * length;
            let color = rgb(CYAN).mix(rgb(LILAC), m.random());
            crystal(m, start, end, side, 0.17 * length, color);
            if j == 0 {
                sparkle(m, end, 0.2, rgb(CYAN));
            }
        }
    }
}

// Specify a continuous skyline in the plane of the tree and place its
// crests along the corresponding perspective rays at different depths.
fn distant(x: f32, y: f32, z: f32) -> V {
    let scale = 1. - z / 25.;
    v(x * scale, y * scale, z)
}

// Extend a line of peaks down toward the fjord. The large breaks in the
// skyline set the direction of the light. Smaller ridges carry snow only
// partway down the rock before disappearing into the mist.
fn ridge(m: &mut Mesh, peaks: &[(f32, f32)], samples: &[f32], far: bool) {
    let noise = |t: f32| {
        let i = t.floor() as usize;
        let a = samples[i % samples.len()];
        let b = samples[(i + 1) % samples.len()];
        a + (b - a) * t.fract()
    };
    let segments = if far { 1000 } else { 700 };
    let z = if far { -23.5 } else { -18.5 };
    let fog = rgb(if far { 0x4d81bf } else { 0x3a6fa7 });
    let start = m.base();
    let mut k = 1;
    for i in 0..=segments {
        let x = 40. * i as f32 / segments as f32 - 20.;
        while x > peaks[k].0 {
            k += 1;
        }
        let (x0, y0) = peaks[k - 1];
        let (x1, y1) = peaks[k];
        let slope = (y1 - y0) / (x1 - x0);
        let t = x + if far { 20. } else { 54. };
        let crags = 0.135 * noise(t * 4.4)
            + 0.088 * noise(t * 9.13)
            + 0.062 * noise(t * 15.71)
            + 0.044 * noise(t * 30.3);
        let height = y0 + (x - x0) * slope + crags * if far { 1. } else { 0.71 };
        let light = (0.51
            + 0.46 * slope
            + 0.29 * noise(t * 5.)
            + 0.31 * noise(t * 12.)
            + 0.17 * noise(t * 24.))
        .clamp(0., 1.);
        let cap = (0.075
            + 0.052 * light
            + 0.079 * noise(t * 4.22)
            + 0.063 * noise(t * 10.7)
            + 0.044 * noise(t * 28.))
        .max(0.017)
            * if far { 1. } else { 0.45 };
        let snow = rgb(0x253d65).mix(rgb(0x7ea8dc), light);
        let stone = rgb(0x101735).mix(rgb(0x304d7b), light);
        let rock = stone * (1.04 + 0.47 * noise(t * 12.4));
        let ice = stone.mix(snow, 0.094 + 0.58 * (noise(t * 19.) + 0.15).max(0.));
        let offset = 0.71 * (t * 1.33).sin() + 0.24 * noise(t * 1.54) + 0.081 * noise(t * 8.);
        let mut ledge = |drop: f32, color: V, drift: f32| {
            let p = distant(
                x + drop * offset + drift,
                height - (height + 2.25) * drop,
                z + 3. * drop,
            );
            let tint = color * if far { 1. } else { 0.68 };
            m.point(p, Z, tint, DISTANT, 0., 0.);
        };
        ledge(0., snow, 0.);
        ledge(
            cap * 0.51,
            snow.mix(rock, 0.54 - 0.45 * noise(t * 17.)),
            0.035 * noise(t * 9.32),
        );
        ledge(cap, snow, 0.042 * noise(t * 41.));
        ledge(cap + 0.017, rock, 0.);
        ledge(
            (0.28 + 0.12 * noise(t * 6.)).max(cap + 0.05),
            ice,
            0.065 * noise(t * 5.13),
        );
        ledge(
            0.49 + 0.1 * noise(t * 8.),
            rock.mix(fog, 0.24),
            0.082 * noise(t * 3.41),
        );
        ledge(
            0.68 + 0.031 * noise(t * 5.1),
            stone.mix(fog, 0.78),
            0.067 * noise(t * 4.7),
        );
        ledge(1., fog, 0.);
    }
    m.grid(start, 7, segments);
}

fn fjord(m: &mut Mesh) {
    m.anim(0, 0.);
    // Two independent ranges flank the low saddle behind the fir.
    let divide = [
        (-20., -2.24),
        (-15., 0.11),
        (-12.52, 0.52),
        (-11.37, -0.38),
        (-10.41, 0.38),
        (-9.62, 0.08),
        (-8.24, 0.43),
        (-7.07, -0.19),
        (-6.62, 0.43),
        (-6.48, 0.28),
        (-5.86, 1.03),
        (-5.55, 0.48),
        (-5.08, 0.17),
        (-4.62, 0.44),
        (-3.84, -0.37),
        (-3.52, -0.19),
        (-2.67, -0.61),
        (-2.23, -0.44),
        (-1.25, -0.95),
        (1.44, -0.98),
        (2.76, -0.43),
        (3.47, -0.49),
        (3.97, 0.15),
        (4.26, -0.03),
        (4.74, 0.23),
        (4.94, 0.14),
        (5.46, 0.72),
        (5.7, 0.45),
        (5.98, 0.63),
        (6.18, 0.29),
        (6.64, 0.42),
        (7.18, -0.03),
        (7.5, 0.09),
        (8.08, -0.27),
        (8.95, 0.28),
        (9.22, 0.24),
        (10.65, 0.83),
        (12.14, -0.52),
        (13.25, 0.09),
        (15.77, 0.45),
        (20., -2.24),
    ];
    let foothills = [
        (-20., -2.24),
        (-13., -0.75),
        (-11., 0.06),
        (-9.86, -0.58),
        (-8.62, -0.4),
        (-7.93, -0.6),
        (-7.52, -0.42),
        (-5.84, -1.05),
        (-5.13, -0.67),
        (-4.77, -0.74),
        (-4.18, -0.44),
        (-3.21, -1.19),
        (-2.75, -1.04),
        (-1.31, -1.42),
        (1.17, -1.63),
        (2.04, -1.36),
        (2.92, -0.91),
        (3.4, -1.01),
        (4.19, -0.73),
        (5.6, -1.24),
        (6.27, -0.86),
        (6.66, -0.92),
        (7.26, -0.45),
        (7.82, -0.48),
        (8.59, 0.02),
        (10.7, -1.02),
        (13.2, -0.51),
        (20., -2.24),
    ];
    let samples: [f32; 132] = std::array::from_fn(|_| m.rand(-1., 1.));
    ridge(m, &divide, &samples, true);
    ridge(m, &foothills, &samples, false);

    // Low, fractured shelves of ice mark the waterline.
    let start = m.base();
    for i in -120..=120 {
        let x = i as f32 * 0.15;
        let height =
            0.28 + 0.12 * (x * 0.92).sin() + 0.054 * (x * 2.31).sin() + m.rand(-0.06, 0.065);
        let a = distant(x - 0.04, -2.25 + height, -13.3);
        let b = distant(x - 0.02, -2.29 + height, -13.);
        let c = distant(x, -2.25, -12.7);
        let shade = rgb(0x153354) * m.rand(0.54, 1.06);
        m.point(a, Z, shade * 1.89, DISTANT, 0., 0.);
        m.point(b, Z, shade * 0.83, DISTANT, 0., 0.);
        m.point(c, Z, shade.mix(rgb(0x102035), 0.7), DISTANT, 0., 0.);
    }
    m.grid(start, 2, 240);
    for _ in 0..640 {
        let p = distant(m.rand(-13., 13.), m.rand(-3.13, -2.25), -11.);
        let extent = m.rand(0.028, 0.34);
        let shade = rgb(0x285c93) * m.rand(0.27, 0.86);
        m.panel(p, X * extent, Y * 0.006, shade, DISTANT);
    }
}

fn sky(m: &mut Mesh) {
    m.stars(530);
    for (i, tint) in [0x418adf, 0x705daa, 0x4baac9].into_iter().enumerate() {
        m.anim(13, i as f32);
        let start = m.base();
        for y in [-0.11, 0.64] {
            for k in 0..=384 {
                m.point(V::default(), Z, rgb(tint), 13., k as f32 / 60. - 3.2, y);
            }
        }
        m.grid(start, 384, 1);
    }
    for i in 0..1720 {
        let z = match i {
            0..=108 => m.rand(4., 10.),
            109..=527 => m.rand(-4., 4.),
            _ => m.rand(-17., -5.),
        };
        let p = v(m.rand(-15., 15.), m.rand(-8., 12.), z);
        let size = m.rand(0.018, 0.085) * if z > 4. { 1.72 } else { 1. };
        let tint = rgb(SILVER) * m.rand(0.45, 1.22);
        m.anim(4, p.y);
        m.panel(p, X * size, Y * size, tint, 16.);
    }
    m.anim(0, 0.);
}

pub fn model(m: &mut Mesh) {
    fjord(m);
    plinth(m);
    fir(m);
    crown(m);
    sky(m);
}
