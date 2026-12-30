//! A slowly turning tree of suspended light, with no solid branch surface.
use crate::mesh::*;
mod parcels;

pub fn model(m: &mut Mesh) {
    crown(m);
    lights(m);
    ornaments(m);
    petals(m);
    parcels::model(m);
    m.anim(0, 0.);
}

fn crown(m: &mut Mesh) {
    // The points of the beveled star surround an almost white, raised heart.
    let center = Y * 3.633;
    let corner = |i: i32| {
        face(PI * 0.5 + i as f32 * PI / 5. + 0.037) * if i % 2 == 0 { 0.42 } else { 0.213 }
    };
    m.anim(1, 0.);
    for i in 0..10 {
        let a = corner(i);
        let b = corner(i + 1);
        let rim = if i % 2 == 0 {
            rgb(0x5f51bf)
        } else {
            rgb(0x493b9c)
        };
        let base = m.base();
        for (point, color) in [
            (center + a, rim),
            (center + b, rim),
            (center + Z * 0.156, v(1.65, 1.6, 2.4)),
        ] {
            m.point(point, Z, color, LAMP, 0., 0.);
        }
        m.indices.extend_from_slice(&[base, base + 1, base + 2]);
        m.rod(center + a, center + b, 0.006, rgb(0xf5e8ff), LAMP);
    }
    m.anim(1, 1.);
    for sign in [-1., 1.] {
        let hanger = |s: f32| v(sign * 0.065 * (PI * s).sin(), 3.105 + 0.263 * s, -0.012);
        for i in 0..16 {
            m.rod(
                hanger(i as f32 / 16.),
                hanger((i + 1) as f32 / 16.),
                0.004,
                rgb(0x7765a7),
                LAMP,
            );
        }
    }
    m.anim(12, 0.);
    m.panel(center + Z * 0.18, X * 1.19, Y * 1.19, rgb(0xd1c3ff), 13.);
}

fn spread(m: &mut Mesh) -> f32 {
    (m.random() + m.random() + m.random() - 1.5) * 2.
}

fn lights(m: &mut Mesh) {
    // Half-turns lengthen toward the foot. The filament is a cloud with a
    // dense core, diffuse margins and an independent veil of drifting embers.
    for i in 0..46700 {
        let strand = i < 25900;
        let r = m.random();
        let h = 0.18 * r + 0.82 * r.sqrt();
        let turns = (h * 10.24 - 0.91) * PI;
        let a = if strand {
            turns + 0.13 * spread(m)
        } else {
            TAU * m.random()
        };
        let envelope = (0.013 + h * 2.02) * (1. + 0.022 * (a * 8.7).sin());
        let depth = if strand {
            0.948 + 0.069 * spread(m)
        } else {
            m.random().powf(0.59) * 1.055
        };
        let thickness = if strand { 0.082 } else { 0.115 };
        let radius = envelope * depth;
        let y = 3.125 - h * (4.27 + 1.53 * h) + h.sqrt() * spread(m) * thickness;
        let p = v(-a.cos() * radius, y, a.sin() * radius);
        let shade = m.random();
        let hue = if shade < 0.54 {
            rgb(0x6939be).mix(rgb(0xa077fa), shade / 0.54)
        } else {
            rgb(0xa077fa).mix(rgb(0xddd4ff), (shade - 0.54) / 0.46)
        };
        let spark = m.random();
        let power = if strand { 0.35 } else { 0.305 };
        let size = (0.0044 + 0.0074 * m.random()) * (0.57 + 0.60 * h.sqrt());
        let seed = m.random() * TAU;
        m.anim(3, seed);
        if spark < 0.011 && h > 0.08 {
            let radius = m.rand(0.024, 0.083);
            m.glint(p, radius, hue * 1.42);
        } else {
            let strength = power * (0.43 + 1.82 * m.random().powi(3));
            m.light(p, size, hue * strength);
        }
    }
    // A few lights cross the edge of the spiral, with room for a starburst.
    for _ in 0..141 {
        let t = m.rand(0.11, 1.);
        let p = polar(m.rand(0., TAU)) * m.rand(0.48, 2.12) * t + Y * (3.13 - 5.74 * t);
        let seed = m.random() * TAU;
        let r = m.rand(0.036, 0.098);
        m.anim(3, seed);
        m.glint(p, r, rgb(0xded4ff) * 1.55);
    }
}

fn ornaments(m: &mut Mesh) {
    // The front and back strings share the tree's rotation.
    let gold = rgb(0xe3ad4c);
    let red = rgb(0xab2841);
    let pine = rgb(0x286361);
    let pearl = rgb(0xe6deed);
    m.anim(2, 0.);
    for (x, y, z, r, c) in [
        (0.17, 2.47, 0.10, 0.047, pine),
        (-0.66, 1.54, 0.31, 0.079, gold),
        (0.70, 1.01, 0.42, 0.057, gold),
        (0.94, 0.46, 0.47, 0.103, gold),
        (-0.67, 0.19, 0.75, 0.078, gold),
        (-1.07, -0.1, 0.47, 0.105, pine),
        (0.53, -0.11, 0.8, 0.088, pearl),
        (-1.18, -0.57, -0.45, 0.067, pearl),
        (-0.19, -0.87, 0.56, 0.072, red),
        (0.57, -0.85, -0.92, 0.07, pearl),
        (0.91, -0.91, 0.76, 0.071, gold),
        (1.62, -1.25, 0.12, 0.096, red),
        (0.35, -1.46, -1.33, 0.069, red),
        (1.05, -0.16, -0.53, 0.042, pine),
        (-0.37, 0.89, -0.55, 0.06, gold),
        (-0.80, -1.58, 1.14, 0.079, pine),
    ] {
        let center = v(x, y, z);
        m.ball(center, r, c, GLASS, 18);
        m.frustum(
            center + Y * (0.89 * r),
            center + Y * (1.14 * r),
            r * 0.43,
            r * 0.35,
            rgb(0xfbdd99),
            GOLD,
            10,
        );
        for k in [-0.43, 0., 0.43] {
            let d = r * (1.002_f32 - k * k).sqrt();
            m.ring(
                center + Y * (k * r),
                X * d,
                Z * d,
                r * 0.023,
                rgb(0xeac780),
                GOLD,
                16,
            );
        }
    }
}

fn petals(m: &mut Mesh) {
    // A cupped petal, with a cleft at the outer edge and a curled tip.
    for i in 0..74 {
        let (x, y, z, r, count) = match i {
            0 => (6.10, 3.65, 2.5, 0.257, 5),
            1 => (-8.83, 1.25, 3., 0.24, 5),
            2 => (-0.84, 3.26, 2.7, 0.187, 1),
            3 => (3.28, 2.36, 2., 0.208, 1),
            4 => (5.46, -1.01, 2.6, 0.242, 1),
            5 => (-5.89, -0.34, 3.2, 0.193, 1),
            6 => (-5.07, -4.01, 3.1, 0.23, 1),
            7 => (5.02, -3.62, 2.6, 0.237, 1),
            8 => (6.21, 4.31, 3.8, 0.255, 1),
            9 => (-4.33, -2.64, 1., 0.083, 5),
            _ => (
                m.rand(-10., 10.),
                m.rand(-5., 5.),
                m.rand(-8., 2.),
                m.rand(0.056, 0.173),
                if i % 18 == 0 { 5 } else { 1 },
            ),
        };
        let origin = v(x * (1. - z / 25.), y * (1. - z / 25.), z);
        let seed = m.random() * TAU;
        m.anim(11, origin.y);
        let tone = rgb(0xd2caff).mix(rgb(0x7259b1), m.random() * 0.66);
        let c = if z < 0. {
            tone * (0.72 + z * 0.048)
        } else {
            tone
        };
        if count > 1 {
            m.ball(origin, r * 0.132, rgb(0xf3deb6), LAMP, 9);
        }
        for j in 0..count {
            let axis = seed + TAU * j as f32 / count as f32;
            let out = face(axis);
            let across = face(axis + PI * 0.5);
            let base = m.base();
            for row in 0..=9 {
                let u = row as f32 / 9.;
                for col in 0..=8 {
                    let w = col as f32 / 4. - 1.;
                    let reach = u - 0.092 * u.powi(5) * (-w.abs() * 7.).exp();
                    let span = 0.46 * (PI * u).sin().max(0.).powf(0.51) * u.sqrt();
                    let h = 0.19 * w * w * u + 0.21 * u * u;
                    let p = origin + (out * reach + across * (span * w) + Z * h) * r;
                    let normal = (Z - out * (0.36 * u) - across * (0.36 * w)).unit();
                    m.point(p, normal, c, 4., w, u);
                }
            }
            m.grid(base, 8, 9);
        }
    }
}
