//! A snowy courtyard seen through an open gate on New Year's Eve.
use super::*;

const RED: u32 = 0xdb3027;
const OXBLOOD: u32 = 0x841529;
const WOOD_RED: u32 = 0x57202a;
const INK: u32 = 0x261e36;
const JADE: u32 = 0x127876;
const TILE: u32 = 0x164557;
const BRASS: u32 = 0xe7923d;
const GILDING: u32 = 0xffc65d;
const PEARL: u32 = 0xffe5a3;
const SNOW: u32 = 0xeaf6ff;
const BLUE: u32 = 0x8ba8d7;
const AMBER: u32 = 0xff8325;
const PAINT: f32 = 14.;
const SHADOW: f32 = 15.;
const FLAKE: f32 = 16.;
const FLOOR: f32 = -3.28;

// A soft highlight across the weave keeps the center of each scroll clear for ink.
fn scroll(m: &mut Mesh, p: V, w: f32, h: f32) {
    let upright = w < h;
    let (rim, center) = if upright {
        (0xac0e24, 0xf12b21)
    } else {
        (0x8c0b1b, 0xdc1c1e)
    };
    m.cuboid(
        p - Z * 0.065,
        v(w + 0.039, h + 0.04, 0.056),
        rgb(WOOD_RED),
        WOOD,
    );
    let start = m.base();
    for j in 0..=4 {
        let y = j as f32 * 0.5 - 1.;
        for i in 0..=6 {
            let x = i as f32 / 3. - 1.;
            let c = rgb(center).mix(rgb(rim), (0.7 * x * x + 0.42 * y * y).min(1.));
            m.point(p + v(x * w, y * h, 0.), Z, c, PAINT, x, y);
        }
    }
    m.grid(start, 6, 4);
    for sign in [-1., 1.] {
        let (a, b) = (w - 0.049, h - 0.052);
        let near = p + Z * 0.006;
        m.panel(near + X * (sign * a), X * 0.009, Y * b, rgb(GILDING), LAMP);
        m.panel(near + Y * (sign * b), X * a, Y * 0.009, rgb(GILDING), LAMP);
        for side in [-1., 1.] {
            let q = near + v(side * a, sign * b, 0.006);
            let u = X * (-side);
            let t = Y * (-sign);
            m.panel(
                q + u * 0.069 + t * 0.125,
                u * 0.069,
                t * 0.014,
                rgb(GILDING),
                LAMP,
            );
            m.panel(
                q + u * 0.125 + t * 0.069,
                u * 0.014,
                t * 0.069,
                rgb(GILDING),
                LAMP,
            );
            m.orb(
                q + (u + t) * 0.061,
                v(0.031, 0.031, 0.018),
                rgb(PEARL),
                LAMP,
                8,
            );
        }
        if upright {
            let q = p + Y * (sign * (h + 0.01));
            m.frustum(
                q - X * (w + 0.055),
                q + X * (w + 0.055),
                0.057,
                0.057,
                rgb(BRASS),
                GOLD,
                12,
            );
            for side in [-1., 1.] {
                let end = q + X * (side * (w + 0.074));
                m.ball(end, 0.073, rgb(GILDING), GOLD, 10);
            }
        } else {
            m.rod(
                near - Y * (sign * h) - X * w,
                near - Y * (sign * h) + X * w,
                0.038,
                rgb(BRASS),
                GOLD,
            );
            m.rod(
                near - X * (sign * w) - Y * h,
                near - X * (sign * w) + Y * h,
                0.038,
                rgb(BRASS),
                GOLD,
            );
        }
    }
}

// A rounded drift follows a ridge or a valley between the tiles. Vary
// the section along the roof so snow thins at the ends and forms a lip.
fn drift(m: &mut Mesh, scale: f32, at: impl Fn(f32) -> V) {
    let start = m.base();
    for j in 0..=52 {
        let t = j as f32 / 52.;
        let falloff = (t.min(1. - t) * 10.).min(1.);
        let size = (falloff * (2. - falloff)).sqrt();
        let h = 0.158 + 0.023 * (19. * t).cos() + 0.015 * (41. * t).sin();
        let p = at(t);
        for i in 0..=12 {
            let u = i as f32 / 12.;
            let (s, c) = (TAU * u).sin_cos();
            let q = p + v(0., s * h, c * 0.256) * scale * size;
            let color = rgb(0x8099c1).mix(rgb(SNOW), 0.544 + 0.441 * s);
            m.point(q, v(0., s, c), color, PAINT, u, t);
        }
    }
    m.grid(start, 12, 52);
}

// The front slope follows a concave tile profile. The ridge and eaves have
// different spans, so the end courses flare out as they turn upward.
fn roof(m: &mut Mesh, p: V, scale: f32, close: bool) {
    let at = |u: f32, t: f32| {
        let corner = u.abs().powi(5);
        p + v(
            u * (4.96 - 2.16 * t),
            1.61 * t * t + 0.1 * t + (0.72 - 0.58 * t) * corner,
            -2.77 * t + 0.22 * corner * (1. - t),
        ) * scale
    };
    let (cols, rows) = if close { (42, 7) } else { (24, 3) };
    let step = 2. / cols as f32;
    let thickness = scale * if close { 1. } else { 1.55 };
    for i in 0..cols {
        let u = i as f32 * step - 1.;
        let a = at(u, 0.);
        let b = at(u + step, 0.);
        let tint = rgb(TILE) * m.rand(0.83, 1.12);
        for j in 0..rows {
            let t = j as f32 / rows as f32;
            let s = (j + 1) as f32 / rows as f32;
            let (l, r) = (at(u, t), at(u + step, t));
            let (tl, tr) = (at(u, s), at(u + step, s));
            m.quad(l, r, tr, tl, tint, MATTE);
            let radius = (0.061 - 0.022 * t) * thickness;
            m.frustum(
                l,
                tl,
                radius,
                (0.061 - 0.022 * s) * thickness,
                rgb(JADE),
                MATTE,
                7,
            );
            if close && j > 0 {
                m.rod(l, r, 0.012 * scale, rgb(0x34777a), MATTE);
            }
        }
        // Sandwich the exposed ends of the tiles between glazed drip caps
        // above and a continuous lacquered cornice below.
        let lower = Y * (0.26 * scale);
        m.quad(a - lower, b - lower, b, a, rgb(OXBLOOD), WOOD);
        m.rod(a - lower, b - lower, 0.058 * scale, rgb(0xbb4b24), WOOD);
        m.rod(a, b, 0.074 * thickness, rgb(TILE), MATTE);
        if close {
            let cap = a + Z * 0.049;
            m.orb(cap, v(0.091, 0.083, 0.047), rgb(JADE), MATTE, 10);
            m.orb(
                cap + Z * 0.03,
                v(0.042, 0.042, 0.022),
                rgb(GILDING),
                GOLD,
                8,
            );
            let pin = a - Y * 0.216;
            m.rod(pin, b - Y * 0.216, 0.017, rgb(GILDING), LAMP);
            if i % 2 == 0 {
                let foot = a - Y * 0.33 - Z * 0.13;
                m.cuboid(foot, v(0.074, 0.085, 0.14), rgb(BRASS), WOOD);
                m.panel(foot + Z * 0.142, X * 0.045, Y * 0.04, rgb(GILDING), GOLD);
            }
        }
        let (r, s) = (at(u, 1.), at(u + step, 1.));
        m.rod(r, s, 0.151 * scale, rgb(TILE), MATTE);
    }
    drift(m, scale, |t| {
        at((t - 0.5) * 2.064, 1.) + Y * (0.136 * scale)
    });
    for sign in [-1., 1.] {
        // The hip rafters curl up past the curved tiles like a swallow tail.
        let arc = |i: i32| {
            let t = i as f32 / 14.;
            at(sign, t) + v(sign * 0.19, 0.28, 0.11) * ((-10. * t).exp() * scale)
        };
        for i in 0..14 {
            let (a, b) = (arc(i), arc(i + 1));
            m.rod(a, b, 0.102 * scale, rgb(JADE), MATTE);
            m.rod(
                a + Z * (0.088 * scale),
                b + Z * (0.088 * scale),
                0.025 * scale,
                rgb(GILDING),
                GOLD,
            );
        }
        let end = at(sign, 1.);
        let curl = |t: f32| end + v(sign * (0.55 * t), 0.57 * t * t, -0.18 * t) * scale;
        for j in 0..8 {
            let t = j as f32 / 8.;
            let (a, b) = (curl(t), curl(t + 0.125));
            m.frustum(
                a,
                b,
                (0.175 - 0.115 * t) * scale,
                (0.16 - 0.115 * t) * scale,
                rgb(JADE),
                MATTE,
                8,
            );
            m.rod(
                a + Z * (0.15 * scale),
                b + Z * (0.15 * scale),
                0.03 * scale,
                rgb(BRASS),
                GOLD,
            );
        }
        m.ball(curl(1.), 0.091 * scale, rgb(GILDING), GOLD, 10);
        m.ball(arc(0), 0.122 * scale, rgb(GILDING), GOLD, 10);
        if close {
            drift(m, 1.0, |w| {
                let u = 0.417 + w * 0.576;
                let t = 0.118 + 0.345 * ((1. - u) * 3.).sin() + 0.045 * (w * 12.).cos();
                at(u * sign, t) + Y * 0.038
            });
        }
    }
}

// Raised gilded ribs cross a fluted lantern shell. Its paper becomes amber
// toward the flame and fades to lacquer red against the top and bottom caps.
fn lantern(m: &mut Mesh, p: V, hook: V, r: f32) {
    m.anim(7, 1.2 * p.x);
    m.rod(hook, p + Y * r, 0.033 * r, rgb(BRASS), GOLD);
    let shell = |u: f32, w: f32| {
        let h = (w - 0.5) * 2.08;
        let rib = (u * 16. * TAU).cos();
        p + (polar(u * TAU) * (h.cos() * (0.988 - 0.021 * rib)) + Y * (h.sin() * 0.956)) * r
    };
    let start = m.base();
    for j in 0..=12 {
        let w = j as f32 / 12.;
        for i in 0..=64 {
            let u = i as f32 / 64.;
            let n = polar(u * TAU);
            let light = (n.z.max(0.) * (w * PI).sin()).sqrt();
            let red = rgb(0xac091b).mix(rgb(0xff2313), light);
            let col = red.mix(rgb(0xff832d), light.powi(4) * 0.88);
            m.point(shell(u, w), n, col, LAMP, u, w);
        }
    }
    m.grid(start, 64, 12);
    for k in 0..=8 {
        let u = k as f32 / 16.;
        for j in 0..10 {
            let path = |i: i32| shell(u, i as f32 * 0.1) + polar(u * TAU) * (0.012 * r);
            m.rod(path(j), path(j + 1), 0.015 * r, rgb(0xffab44), GOLD);
        }
    }
    for sign in [-1., 1.] {
        let cap = p + Y * (r * sign * 0.815);
        m.frustum(
            cap,
            cap + Y * (sign * 0.165 * r),
            0.51 * r,
            0.39 * r,
            rgb(OXBLOOD),
            WOOD,
            16,
        );
        for (h, w) in [(0.0, 0.54), (0.143, 0.448)] {
            let a = cap + Y * (h * sign * r);
            m.frustum(
                a,
                a + Y * (sign * 0.05 * r),
                w * r,
                w * r,
                rgb(GILDING),
                GOLD,
                16,
            );
        }
        m.orb(
            cap + Y * (0.18 * sign * r),
            v(0.441, 0.058, 0.441) * r,
            rgb(BRASS),
            GOLD,
            12,
        );
        m.ball(
            cap + Y * (0.211 * sign * r),
            0.142 * r,
            rgb(GILDING),
            GOLD,
            9,
        );
    }
    let stem = p - Y * (1.068 * r);
    m.rod(stem, stem - Y * (0.34 * r), 0.037 * r, rgb(RED), WOOD);
    m.ball(stem - Y * (0.181 * r), r * 0.119, rgb(JADE), GLASS, 9);
    m.ball(stem - Y * (0.302 * r), r * 0.109, rgb(GILDING), GOLD, 9);
    let tassel = stem - Y * (0.349 * r);
    m.frustum(
        tassel,
        tassel - Y * (0.69 * r),
        0.086 * r,
        0.155 * r,
        rgb(RED),
        SILK,
        12,
    );
    for j in 0..8 {
        let dir = polar(TAU * j as f32 / 8.);
        let base = tassel + dir * (0.087 * r);
        let len = m.rand(0.63, 0.80);
        let tip = tassel + (dir * 0.183 - Y * len) * r;
        m.rod(
            base,
            tip,
            r * 0.025,
            rgb(if j % 2 == 0 { AMBER } else { RED }),
            LAMP,
        );
    }
    m.light(p + Z * (r * 1.06), r * 3.13, rgb(0xff7329) * 0.36);
    m.anim(0, 0.);
}

fn gate(m: &mut Mesh) {
    let beam = v(0., 1.91, -1.87);
    m.cuboid(beam, v(3.93, 0.487, 0.617), rgb(OXBLOOD), WOOD);
    m.cuboid(beam - Y * 0.415, v(3.05, 0.137, 0.765), rgb(WOOD_RED), WOOD);
    m.cuboid(beam + Y * 0.174, v(4.14, 0.18, 0.92), rgb(0x224054), MATTE);
    for h in [1.418, 1.708, 1.946, 2.239] {
        m.cuboid(v(0., h, -1.042), v(3.79, 0.021, 0.064), rgb(BRASS), GOLD);
    }
    for side in [-1., 1.] {
        let x = 3.36 * side;
        let p = v(x, FLOOR, -1.84);
        m.frustum(p, p + Y * 5.32, 0.641, 0.612, rgb(OXBLOOD), WOOD, 28);
        m.cuboid(p + Y * 0.172, v(0.694, 0.176, 0.728), rgb(0x596283), MATTE);
        for (y, w, h, c, mat) in [
            (0.31, 0.77, 0.115, BLUE, MATTE),
            (0.438, 0.669, 0.082, BRASS, GOLD),
            (0.561, 0.641, 0.051, RED, WOOD),
            (4.776, 0.634, 0.091, GILDING, GOLD),
            (4.905, 0.709, 0.156, RED, WOOD),
        ] {
            let a = p + Y * y;
            m.frustum(a, a + Y * h, w, w, rgb(c), mat, 24);
        }
        for (y, w, h, c) in [
            (1.74, 0.698, 0.098, WOOD_RED),
            (1.87, 0.792, 0.044, BRASS),
            (2.04, 0.954, 0.138, OXBLOOD),
            (2.256, 1.15, 0.086, JADE),
            (2.382, 1.25, 0.056, BRASS),
        ] {
            m.cuboid(v(x, y, -1.478), v(w, h, 0.561), rgb(c), WOOD);
        }
        for j in -2..=2 {
            let a = v(x + 0.392 * j as f32, 2.075, -0.862);
            m.cuboid(a, v(0.119, 0.128, 0.127), rgb(0xb93d1d), WOOD);
            m.orb(a + Z * 0.12, v(0.062, 0.062, 0.025), rgb(GILDING), GOLD, 9);
        }
        scroll(m, v(x, -0.65, -1.10), 0.445, 2.07);
        lantern(
            m,
            v(2.439 * side, 1.512, -0.434),
            v(2.439 * side, 2.352, -0.668),
            0.394,
        );
        lantern(
            m,
            v(4.493 * side, 1.475, -0.21),
            v(4.493 * side, 2.765, -0.358),
            0.573,
        );
    }
    scroll(m, v(0., 1.74, -0.92), 1.71, 0.52);
    roof(m, v(0., 2.572, -0.293), 1., true);
}

fn hall(m: &mut Mesh, p: V, size: f32) {
    let eave = p + Y * (3.21 * size);
    m.cuboid(
        p + v(0., 1.605, -1.83) * size,
        v(4.19, 1.605, 1.21) * size,
        rgb(WOOD_RED),
        WOOD,
    );
    roof(m, eave, size, false);
    for i in -2..=2 {
        let q = p + v(i as f32 * 1.63, 1.71, -0.51) * size;
        let light = rgb(0xffab53) * m.rand(0.59, 0.86);
        m.cuboid(q, v(0.746, 1.076, 0.113) * size, rgb(INK), WOOD);
        let win = q + Z * (0.121 * size);
        m.panel(win, X * (0.635 * size), Y * (0.954 * size), light, LAMP);
        for k in -2..=2 {
            let x = k as f32 * 0.219;
            let y = k as f32 * 0.295;
            m.panel(
                win + v(x, 0., 0.014) * size,
                X * (0.021 * size),
                Y * (0.98 * size),
                rgb(WOOD_RED),
                WOOD,
            );
            if k != 0 {
                m.panel(
                    win + v(0., y, 0.026) * size,
                    X * (0.66 * size),
                    Y * (0.022 * size),
                    rgb(WOOD_RED),
                    WOOD,
                );
            }
        }
        for j in 0..4 {
            let a = j as f32 * PI * 0.5;
            let corner = |a: f32| win + (face(a) * 0.457 + Z * 0.049) * size;
            m.rod(
                corner(a),
                corner(a + PI * 0.5),
                size * 0.041,
                rgb(OXBLOOD),
                WOOD,
            );
        }
        m.light(win + Z * (0.071 * size), 1.92 * size, light * 0.28);
    }
    for i in 0..=5 {
        let base = p + X * ((i as f32 - 2.5) * 1.634 * size);
        m.rod(
            base,
            base + Y * (size * 3.16),
            size * 0.127,
            rgb(OXBLOOD),
            WOOD,
        );
    }
}

fn pine(m: &mut Mesh, p: V, h: f32) {
    m.rod(p, p + Y * (0.74 * h), 0.047 * h, rgb(WOOD_RED), WOOD);
    let phase = m.rand(0., TAU);
    let sides = if p.z < -10. { 16 } else { 48 };
    // A rolled lip of snow overhangs each whorl of branches. The underside
    // stays blue in shadow and the top catches light from the left.
    let profile = [
        (0.68, 0.039, 0x132d45),
        (0.98, 0.012, 0x154355),
        (0.95, 0.041, 0x187171),
        (0.74, 0.101, 0x1e666d),
        (0.75, 0.052, 0x718aac),
        (0.89, 0.050, 0x97b3d1),
        (0.944, 0.074, 0xc3d8ed),
        (0.886, 0.096, 0xe7efff),
        (0.61, 0.159, 0xeff6ff),
        (0.435, 0.214, 0xc6daf6),
        (0.268, 0.282, 0xd3e7ff),
        (0.162, 0.344, 0xebf5ff),
        (0.083, 0.362, 0xf4faff),
        (0.0, 0.368, 0xf4faff),
    ];
    for k in 0..4 {
        let w = (0.262 - k as f32 * 0.034) * h;
        let base = p + Y * ((0.119 + k as f32 * 0.178) * h);
        let start = m.base();
        for (r, y, c) in profile {
            for i in 0..=sides {
                let u = i as f32 / sides as f32;
                let a = u * TAU;
                let d = polar(a);
                let turn = a * 7. + phase + 2.41 * k as f32;
                let tip = 0.5 + 0.5 * turn.cos();
                let lobe = tip * (0.9 + 0.17 * (3. * a + phase).sin());
                let radius = w * r * (0.842 + 0.145 * lobe);
                let level = y - 0.048 * lobe * r * r + 0.009 * (3. * a).cos() * r;
                let q = base + d * radius + Y * (h * level);
                let norm = (d + Y * 0.45 + Y.cross(d) * (turn.sin() * r * 0.33)).unit();
                let blend = (0.83 + 0.17 * norm.dot(v(-0.605, 0.256, 0.74))).min(1.);
                let tint = rgb(c) * blend;
                m.point(q, norm, tint, PAINT, u, y);
            }
        }
        m.grid(start, sides, profile.len() - 1);
    }
}

fn backdrop(m: &mut Mesh) {
    // Recess the center hall well behind the gate, so the windows soften
    // into points of warm light between the guests.
    hall(m, v(0., FLOOR, -12.3), 1.09);
    for side in [-1., 1.] {
        hall(m, v(7.96 * side, FLOOR, -6.31), 0.99);
        for j in 0..14 {
            let x = (4.59 + j as f32 * 1.99 + m.rand(-0.6, 0.6)) * side;
            let z = m.rand(-19.5, -11.);
            let h = m.rand(3.8, 7.96);
            pine(m, v(x, FLOOR, z), h);
        }
        for (x, z, h) in [
            (3.54, -6.7, 4.64),
            (5.76, -4.56, 3.85),
            (8.72, -2.01, 5.84),
            (12.41, -4.2, 4.4),
        ] {
            pine(m, v(x * side, FLOOR, z), h);
        }
    }
    let garland = |u: f32| v(u * 4.05, 0.923 + 0.804 * u * u, -6.07 - u * u * 0.87);
    for i in 0..26 {
        let t = i as f32 / 13. - 1.;
        let a = garland(t);
        m.rod(a, garland(t + 1. / 13.), 0.022, rgb(WOOD_RED), WOOD);
        let r = if i % 3 == 1 { 0.092 } else { 0.045 };
        let c = rgb(if i % 3 == 1 { 0xff4721 } else { PEARL });
        m.orb(a - Y * r, v(r, r * 1.19, r), c, LAMP, 9);
        m.anim(1, a.x);
        m.light(a + Z * (1.1 * r) - Y * r, r * 6.4, c * 0.58);
        m.anim(0, 0.);
    }
}

// Cup each individual petal toward the viewer, around a tiny golden center.
fn bloom(m: &mut Mesh, p: V, r: f32) {
    let angle = m.rand(0., TAU);
    let tint = rgb(0xff5e72).mix(rgb(0xffd3ca), m.random());
    for j in 0..5 {
        let radial = face(angle + j as f32 * TAU / 5.);
        let tangent = Z.cross(radial);
        let middle = p + (radial * 0.51 + Z * 0.14) * r;
        let first = m.base();
        m.point(middle, Z, rgb(0xe8556b), LAMP, 0., 0.);
        for i in 0..=7 {
            let (s, c) = (i as f32 * TAU / 7.).sin_cos();
            let q = middle
                + (radial * (0.537 * c) + tangent * (0.385 * s) + Z * (0.062 + 0.15 * c)) * r;
            m.point(q, Z, tint, LAMP, c, s);
            if i > 0 {
                m.indices
                    .extend_from_slice(&[first, first + i, first + i + 1]);
            }
        }
    }
    m.ball(p + Z * (0.21 * r), 0.235 * r, rgb(GILDING), LAMP, 6);
}

fn plum(m: &mut Mesh, p: V, side: f32) {
    let local = |x: f32, y: f32, z: f32| p + v(x * side, y, z);
    let trunk = [
        p,
        local(-0.21, 0.98, 0.16),
        local(0.114, 1.87, 0.21),
        local(0.023, 2.623, 0.01),
        local(0.694, 3.504, 0.15),
        local(0.772, 4.496, 0.12),
        local(1.315, 5.02, 0.07),
    ];
    for (i, seg) in trunk.windows(2).enumerate() {
        let width = 0.248 - 0.037 * i as f32;
        m.frustum(
            seg[0],
            seg[1],
            width,
            width - 0.037,
            rgb(0x572936),
            WOOD,
            10,
        );
        m.ball(seg[0], width, rgb(0x572936), WOOD, 8);
    }
    // Stagger the forks and vary their depth to leave the scrolls unobstructed.
    for (i, dx, dy) in [
        (1, -1.57, 0.982),
        (1, 1.59, 1.326),
        (2, -1.14, 0.941),
        (2, 1.65, 0.825),
        (3, -0.53, 1.619),
        (4, -1.43, 1.092),
        (4, 1.94, 0.91),
        (5, -1.624, 0.988),
    ] {
        let a = trunk[i];
        let end = a + v(side * dx, dy * m.rand(0.88, 1.09), m.rand(-0.244, 0.402));
        let elbow = a.mix(end, 0.514) + Y * m.rand(-0.32, 0.21);
        m.frustum(a, elbow, 0.118, 0.066, rgb(WOOD_RED), WOOD, 8);
        m.frustum(elbow, end, 0.069, 0.015, rgb(WOOD_RED), WOOD, 8);
        for j in 0..4 {
            let q = elbow.mix(end, j as f32 * 0.312);
            let twig = q + v(
                m.rand(-0.309, 0.303),
                m.rand(0.16, 0.51),
                m.rand(-0.24, 0.21),
            );
            m.frustum(q, twig, 0.036, 0.014, rgb(WOOD_RED), WOOD, 6);
            let r = m.rand(0.089, 0.158);
            bloom(m, twig, r);
            if j % 2 == 0 {
                bloom(m, q + Z * 0.054, 0.91 * r);
                m.orb(q + Y * 0.12, v(0.203, 0.075, 0.116), rgb(SNOW), MATTE, 9);
            } else {
                m.ball(twig.mix(q, 0.38), 0.055, rgb(0xf63c56), LAMP, 8);
            }
        }
    }
}

fn path_light(m: &mut Mesh, p: V) {
    for (height, width, depth, color) in [
        (0.08, 0.512, 0.105, 0x566284),
        (0.223, 0.441, 0.084, BLUE),
        (0.375, 0.31, 0.078, INK),
        (0.483, 0.382, 0.045, BRASS),
        (1.132, 0.384, 0.045, BRASS),
        (1.207, 0.464, 0.054, TILE),
    ] {
        m.cuboid(p + Y * height, v(width, depth, width), rgb(color), MATTE);
    }
    let center = p + Y * 0.81;
    m.cuboid(center, v(0.302, 0.314, 0.302), rgb(0xffb546), LAMP);
    for side in [-1., 1.] {
        for depth in [-1., 1.] {
            m.cuboid(
                center + v(0.296 * side, 0., 0.296 * depth),
                v(0.043, 0.325, 0.043),
                rgb(WOOD_RED),
                WOOD,
            );
        }
        let a = center + Z * 0.314;
        m.rod(
            a + X * (0.247 * side),
            a + Y * 0.278,
            0.021,
            rgb(OXBLOOD),
            WOOD,
        );
        m.rod(
            a + X * (0.247 * side),
            a - Y * 0.278,
            0.021,
            rgb(OXBLOOD),
            WOOD,
        );
    }
    let cap = center + Y * 0.44;
    m.frustum(cap, cap + Y * 0.206, 0.608, 0.182, rgb(JADE), MATTE, 8);
    m.orb(
        cap + Y * 0.125,
        v(0.493, 0.139, 0.493),
        rgb(SNOW),
        MATTE,
        16,
    );
    m.ball(cap + Y * 0.282, 0.11, rgb(GILDING), GOLD, 12);
    m.light(center + Z * 0.367, 1.52, rgb(AMBER) * 0.782);
    m.panel(
        p + Y * 0.029,
        X * 1.68,
        Z * 2.19,
        rgb(0xff8534) * 0.78,
        HALO,
    );
}

// A single height field keeps the snowbanks continuous up to the edge of
// the paving. Local depressions mark the two warm lantern pedestals.
fn snowbank(m: &mut Mesh, side: f32) {
    let edge = |z: f32| 2.823 + 0.196 * (1.762 * z + side).sin() + 0.206 * (z * 0.64).cos();
    let lamp = |x: f32, z: f32| (-((x - 3.97).powi(2) + (z - 1.47).powi(2)) * 1.388).exp();
    let height = |x: f32, z: f32| {
        let w = (x - edge(z)).max(0.);
        let rise = 1. - (-w * 1.58).exp();
        let crest = 0.5 + 0.5 * (2.31 * z + 0.865 * x + (2.07 * x + side).sin()).sin();
        let undulation = 0.107 * (x * 2.46 + z * 1.41).sin() + 0.12 * (z * 0.73 - x + side).cos();
        let rolling = (0.285 + 0.258 * crest + undulation) * rise.sqrt() + 0.047 * rise;
        rolling * (1. - lamp(x, z) * 0.82) * ((10.2 - z) * 0.62).clamp(0., 1.)
    };
    let first = m.base();
    for j in 0..=96 {
        let z = -4.72 + j as f32 * 0.158;
        for i in 0..=64 {
            let x = edge(z) + i as f32 * 0.169;
            let h = height(x, z);
            let slope = v(
                (height(x - 0.04, z) - height(x + 0.04, z)) * side,
                0.08,
                height(x, z - 0.04) - height(x, z + 0.04),
            )
            .unit();
            let sun = slope.dot(v(-0.426, 0.661, 0.612));
            let lit = (0.28 * h + 0.69 * sun + 0.032).clamp(0., 1.);
            let blue = rgb(0x6d83b1).mix(rgb(0xe5f3ff), lit);
            let c = blue.mix(rgb(0xffcc8b), lamp(x, z).sqrt() * 0.73);
            let tint = c.mix(rgb(0x5c7299), ((z - 5.2) * 0.2).clamp(0., 1.));
            m.point(v(x * side, FLOOR + h, z), slope, tint, PAINT, x, z);
        }
    }
    m.grid(first, 64, 96);
}

fn path(m: &mut Mesh) {
    // Let the warm light fall off along the paving stones and turn blue
    // toward the edge of the snow. Bake it into the static pass.
    let light = |p: V| {
        let dist = ((p.x.abs() - 3.86).powi(2) + (p.z - 1.65).powi(2)) * 0.221;
        let gate = (p.z * p.z + p.x * p.x) * 0.029;
        let ambient = rgb(0x344970).mix(rgb(0xb6c2dc), (-gate).exp());
        ambient.mix(rgb(0xffcf8c), (-dist).exp())
    };
    // Blend into the sky shader's lower field before the near clipping
    // plane. This continuation is visible below the path in portrait mode.
    let fade = |c: V, z: f32| c.mix(v(0.18, 0.24, 0.4), ((z - 8.5) / 2.68).clamp(0., 1.));
    let base = m.base();
    for z in [-25.78, 8.5, 11.18, 11.78] {
        for x in [-38., 38.] {
            let p = v(x, FLOOR - 0.036, z);
            m.point(p, Y, fade(rgb(0x607397), z), PAINT, x, z);
        }
    }
    m.grid(base, 1, 3);
    for row in -9..=8 {
        let z = row as f32 * 1.32;
        for i in -3..=2 {
            let x = (i as f32 + 0.5) * 1.15;
            let shade = m.rand(0.95, 1.074);
            let start = m.base();
            for j in [-1., 1.] {
                for k in [-1., 1.] {
                    let p = v(x + 0.568 * k, FLOOR, z + 0.645 * j);
                    m.point(p, Y, fade(light(p) * shade, p.z), PAINT, k, j);
                }
            }
            m.grid(start, 1, 1);
        }
    }
    for side in [-1., 1.] {
        let shadow = v(1.21 * side, FLOOR + 0.01, 1.);
        m.panel(shadow, X * 1.55, Z * 1.674, rgb(0x453c57), SHADOW);
        m.panel(
            shadow + Y * 0.006,
            X * 1.14,
            Z * 0.87,
            rgb(0x30283c),
            SHADOW,
        );
        snowbank(m, side);
        path_light(m, v(side * 3.968, FLOOR + 0.042, 1.47));
        plum(m, v(5.821 * side, FLOOR, 0.438), side);
    }
    for _ in 0..120 {
        let p = v(m.rand(-3.17, 3.17), FLOOR + 0.012, m.rand(1.14, 9.8));
        let axis = polar(m.rand(0., TAU));
        let c = rgb(if m.random() < 0.48 { 0xff6a5b } else { GILDING });
        m.panel(p, axis * 0.065, axis.cross(Y) * 0.035, c, LAMP);
    }
}

fn night(m: &mut Mesh) {
    m.stars(290);
    let moon = v(-7.44, 6.971, -17.24);
    let center = m.base();
    m.point(moon, Z, rgb(0xfffbcf), PAINT, 0., 0.);
    for i in 0..=64 {
        let d = face(TAU * i as f32 / 64.);
        let c = rgb(0xffdb9e).mix(rgb(0xfff7dc), 0.5 + d.y * 0.5);
        m.point(moon + d * 0.698, Z, c, PAINT, d.x, d.y);
        if i > 0 {
            m.indices
                .extend_from_slice(&[center, center + i, center + i + 1]);
        }
    }
    m.light(moon + Z * 0.09, 2.891, rgb(0xffbd65) * 0.49);
    m.light(moon + Z * 0.11, 4.816, rgb(0xffbc88) * 0.22);
    // Leave the first frame clear. Each subsequent burst lights a different
    // patch of sky and the last fades before the loop returns to moonlight.
    for (j, (x, y, col)) in [
        (-9.56, 5.796, 0xff997e),
        (7.72, 6.77, 0xffc65b),
        (-9.435, 3.48, 0x55e1d2),
        (6.513, 5.836, 0xff7461),
        (-10.71, 5.42, 0xffed83),
        (9.39, 4.62, 0xffae51),
    ]
    .into_iter()
    .enumerate()
    {
        let center = v(x, y, -10.72);
        for k in 0..134 {
            m.anim(10, j as f32 * 1000. + k as f32);
            let c = rgb(col).mix(rgb(PEARL), m.random() * 0.554);
            m.light(center, 0.113, c * 1.32);
            if k % 16 == 0 {
                m.glint(center, 0.159, c * 0.594);
            }
        }
    }
    for _ in 0..549 {
        let p = v(m.rand(-16., 16.), m.rand(-8., 12.), m.rand(-13., 5.4));
        let r = m.rand(0.022, 0.099);
        m.anim(4, p.y);
        m.panel(p, X * r, Y * r, rgb(SNOW) * 0.82, FLAKE);
    }
    m.anim(0, 0.);
}

pub fn model(m: &mut Mesh) {
    night(m);
    backdrop(m);
    gate(m);
    path(m);
}
