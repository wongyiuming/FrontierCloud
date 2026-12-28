use super::*;

const BRASS: u32 = 0xd99341;
const IVORY: u32 = 0xffdfa1;
const SCARLET: u32 = 0xb21b34;
const GREEN: u32 = 0x135242;
const SNOW: u32 = 0xbdd4e4;

fn spray(m: &mut Mesh, a: V, b: V, r: f32, snow: f32) {
    let dir = (b - a).unit();
    let right = dir.cross(Y).unit();
    let up = right.cross(dir);
    let main = rgb(GREEN) * m.rand(0.4, 1.25);
    m.frustum(a, b, r * 0.14, r * 0.012, rgb(0x3d372c), WOOD, 4);
    let cold = m.random() < snow;
    for i in 0..13 {
        let k = i as f32 / 13.;
        let base = a.mix(b, k);
        let reach = r * (1. - k * 0.7);
        let tip = base + dir * (reach * m.rand(1., 2.));
        let color = main.mix(rgb(0x57a577), m.rand(0., 0.26));
        for j in [-1., 1.] {
            let to =
                tip + right * (j * reach * m.rand(0.42, 1.26)) + up * (reach * m.rand(-0.42, 0.62));
            m.tri(base, base + right * (j * reach * 0.33), to, color, PINE);
            m.tri(
                base,
                base + up * (reach * 0.22),
                to + up * (reach * 0.42),
                color * 1.26,
                PINE,
            );
        }
        if cold && i < 9 {
            let p = base + up * (reach * 0.25);
            m.tri(
                p - right * (reach * 0.42),
                p + right * (reach * 0.38),
                tip + up * (reach * 0.46),
                rgb(SNOW) * (0.48 + 0.41 * k),
                MATTE,
            );
        }
    }
}

fn radius(h: f32) -> f32 {
    2.64 * (1. - h).powf(0.83) + 0.07
}

fn evergreen(m: &mut Mesh) {
    m.frustum(
        v(0., -4., 0.),
        v(0., 3.72, 0.),
        0.33,
        0.025,
        rgb(0x593128),
        WOOD,
        15,
    );
    for layer in 0..14 {
        let t = layer as f32 / 14.;
        let y = -2.92 + t * 6.68;
        let count = 16 - layer / 2;
        for j in 0..count {
            let a = j as f32 / count as f32 * TAU + t * 25. + m.rand(-0.06, 0.06);
            let out = polar(a);
            let tangent = Y.cross(out);
            let span = radius(t) * m.rand(0.84, 1.08);
            let root = Y * (y + 0.45);
            let reach = |u: f32| {
                root + out * (span * u)
                    + Y * (-0.78 * u + 0.54 * u.powi(5)) * (1. - t * 0.41)
                    + tangent * (u * u * 0.1)
            };
            m.frustum(root, reach(0.73), 0.052, 0.018, rgb(0x382717), MATTE, 5);
            let mut prev = root;
            for step in 1..=10 {
                let f = step as f32 * 0.1;
                let p = reach(f);
                let br = (1. - t * 0.58) * (1. - f * 0.47);
                for j in [-1., 0., 1.] {
                    let end = p
                        + (out * m.rand(0.27, 0.58)
                            + tangent * (j * m.rand(0.4, 0.7))
                            + Y * m.rand(-0.38, 0.41))
                            * br;
                    spray(m, prev, end, 0.19 * br, if f > 0.78 { 0.21 } else { 0.047 });
                    if m.random() < 0.34 {
                        let phase = m.rand(0., TAU);
                        m.anim(1, phase);
                        let heat = rgb(0xffb446).mix(rgb(0xffedd2), m.random());
                        m.light(end, 0.135, heat);
                        m.glint(end, 0.065, heat);
                        m.anim(0, 0.);
                    }
                }
                prev = p;
            }
        }
    }
    for i in 0..7 {
        let u = i as f32 / 7.;
        let a = polar(i as f32 * 2.4);
        spray(
            m,
            Y * (3.18 + u * 0.49),
            Y * (3.52 + u * 0.29) + a * ((1. - u) * 0.17),
            0.083,
            0.22,
        );
    }
}

fn ornament(m: &mut Mesh, p: V, r: f32, i: usize) {
    let color = rgb([
        0xe8a84b, 0x9e1026, 0xe4d2a1, 0xfcbb48, 0xbf233a, 0xaa0017, 0xc9e7f6, 0xa9c5dd,
    ][i % 8]);
    m.rod(p + Y * r, p + Y * (r * 2.9), 0.005, rgb(BRASS), GOLD);
    m.frustum(
        p + Y * (0.85 * r),
        p + Y * (r * 1.25),
        r * 0.21,
        r * 0.16,
        rgb(BRASS),
        GOLD,
        6,
    );
    match i % 12 {
        3 => {
            m.frustum(
                p + Y * r,
                p - Y * (r * 0.81),
                r * 0.44,
                r * 0.95,
                rgb(0xe8a643),
                GOLD,
                12,
            );
            m.ball(p - Y * r, 0.22 * r, rgb(IVORY), GOLD, 7);
            m.ring(
                p - Y * (r * 0.81),
                X * r,
                Z * r,
                0.09 * r,
                rgb(IVORY),
                GOLD,
                12,
            );
        }
        6 => {
            m.frustum(
                p + Y * r,
                p - Y * (r * 1.94),
                r * 0.52,
                0.006,
                rgb(0xd9eaff),
                GLASS,
                7,
            );
            m.glint(p + Z * (r * 0.26), r * 0.82, rgb(0xaaceff));
        }
        9 => {
            m.ring(p, X * r, Y * r, 0.012, rgb(IVORY), GOLD, 16);
            m.ring(p, (X + Z) * (r * 0.63), Y * r, 0.012, rgb(BRASS), GOLD, 16);
            m.ball(p, r * 0.41, color, GOLD, 9);
        }
        11 => {
            for j in 0..5 {
                let a = j as f32 * TAU / 5.;
                m.orb(
                    p + face(a) * (r * 0.63),
                    v(0.29, 0.33, 0.34) * r,
                    rgb(0xfee4ca),
                    GLASS,
                    7,
                );
            }
        }
        7 => {
            for j in 0..16 {
                let g = j as f32;
                let f = g / 16.;
                let base =
                    p + polar(g * 2.39) * (r * 0.44 * (PI * f).sin()) + Y * ((f - 0.5) * r * 1.76);
                let shade = rgb(0x986541).mix(rgb(0x6a4228), f);
                m.orb(base, v(0.29, 0.38, 0.29) * r, shade, WOOD, 6);
            }
        }
        10 => {
            for j in 0..5 {
                let ang = j as f32 * TAU / 5. + PI * 0.5;
                let a = p + face(ang) * r;
                m.tri(
                    p - Z * 0.01,
                    a,
                    p + face(ang + 2.51) * r,
                    rgb(0xfec877),
                    WOOD,
                );
            }
        }
        _ => {
            m.ball(p, r, color, if i % 4 == 0 { SILK } else { GLASS }, 14);
            if i % 3 == 2 {
                m.ring(p, X * r, Z * r, 0.009, rgb(IVORY), GOLD, 16);
            }
        }
    }
}

fn strings(m: &mut Mesh) {
    for l in 0..9 {
        let h = 0.021 + l as f32 * 0.102;
        let n = (TAU * radius(h) * 11.) as usize;
        let mut past = v(0., 0., 0.);
        let mut last_edge = past;
        let mut last_ribbon = past;
        for j in 0..=n {
            let theta = j as f32 * TAU / n as f32;
            let a = theta + 0.6 * l as f32;
            let dip = (theta * 5.).cos() * 0.165;
            let r = radius(h) + 0.14 + 0.056 * (theta * 8.).sin();
            let p = polar(a) * r + Y * (-2.94 + 6.73 * h + dip);
            let ribbon = p + Y * (0.22 + 0.08 * (theta * 4.).sin()) + polar(a) * 0.035;
            let edge = ribbon + Y * 0.124 + polar(a) * (0.079 * (theta * 9.).cos());
            if j > 0 {
                m.rod(past, p, 0.008, rgb(BRASS), GOLD);
                if l % 2 == 0 {
                    m.quad(
                        last_ribbon,
                        last_edge,
                        edge,
                        ribbon,
                        rgb(if l % 4 == 0 { SCARLET } else { 0xe8b664 }),
                        VELVET,
                    );
                    m.rod(last_ribbon, ribbon, 0.007, rgb(0xd89c3b), GOLD);
                    m.rod(last_edge, edge, 0.008, rgb(IVORY), GOLD);
                }
            }
            last_ribbon = ribbon;
            last_edge = edge;
            past = p;
            if j % 2 == 0 {
                let hue = rgb(0xffb845).mix(rgb(0xffebc7), m.random());
                m.anim(1, a * 3. + h * TAU);
                m.ball(p, 0.026, hue, LAMP, 5);
                m.light(p + Z * 0.03, 0.21, hue);
                if j % 8 == 0 {
                    m.glint(p + Z * 0.07, 0.15, hue);
                }
                m.anim(0, 0.);
            }
            if j % 7 == 2 {
                let drop = m.rand(0.12, 0.31);
                let size = m.rand(0.064, 0.164) * (1. - 0.35 * h);
                ornament(m, p - Y * drop + polar(a) * 0.08, size, (j + l * 4) % 12);
            }
        }
    }
    let center = v(0., 3.92, 0.);
    for i in 0..16 {
        let point = |j: i32| {
            center
                + face(j as f32 * PI / 8.)
                    * match j % 4 {
                        0 => 0.59,
                        2 => 0.37,
                        _ => 0.135,
                    }
        };
        m.tri(
            point(i),
            point(i + 1),
            center + Z * 0.18,
            rgb(if i % 2 == 0 { 0xe18e36 } else { 0xffefba }),
            GOLD,
        );
    }
    m.anim(1, 0.);
    m.glint(center + Z * 0.2, 0.81, rgb(0xffeab4));
    m.light(center + Z * 0.25, 1.14, rgb(0xf58423));
    m.anim(0, 0.);
}

fn village(m: &mut Mesh) {
    for ring in 0..2 {
        let n = if ring == 0 { 51 } else { 17 };
        for i in 0..n {
            let outer = ring == 0;
            let scale = if outer { 1.7 } else { 0.52 };
            let p = if outer {
                v((i as f32 - 25.) * 1.2, -6.7, m.rand(-17., -12.))
            } else {
                let a = i as f32 * PI / 17.;
                v(
                    (3.35 + a.sin()) * if i % 2 == 0 { 1. } else { -1. },
                    -4.15,
                    m.rand(-4., 2.),
                )
            };
            let w = m.rand(0.38, 0.62) * scale;
            let h = m.rand(0.7, 1.9) * scale;
            let c = rgb([0x3d5065, 0x792e25, 0x865441, 0x1b5963][i % 4]);
            m.cuboid(p + Y * (h * 0.5), v(w, h * 0.5, w * 0.65), c, WOOD);
            for sign in [-1., 1.] {
                let top = p + Y * (h + w);
                let bottom = p + Y * h + X * (sign * w * 1.21);
                m.quad(
                    top - Z * w,
                    top + Z * w,
                    bottom + Z * w,
                    bottom - Z * w,
                    rgb(SNOW),
                    MATTE,
                );
                m.tri(
                    p + Y * h + Z * (w * 0.65),
                    top + Z * (w * 0.65),
                    bottom + Z * (w * 0.65),
                    c,
                    MATTE,
                );
                for k in 0..3 {
                    let win = p
                        + Y * ((k as f32 * 0.29 + 0.19) * h)
                        + X * (sign * w * 0.47)
                        + Z * (w * 0.68);
                    let glow = rgb(IVORY) * m.rand(0.4, 1.);
                    m.panel(win, X * (w * 0.17), Y * (h * 0.088), glow, LAMP);
                    m.rod(
                        win - Y * (h * 0.09) + Z * 0.01,
                        win + Y * (h * 0.09) + Z * 0.01,
                        w * 0.015,
                        c,
                        WOOD,
                    );
                }
            }
            if i % 3 == 1 {
                m.cuboid(
                    p + Y * (h + 0.78 * w) + X * (w * 0.57),
                    v(0.16 * w, 0.45 * w, 0.13 * w),
                    c,
                    MATTE,
                );
            }
        }
    }
}

fn train(m: &mut Mesh) {
    for r in [0.95, 1.05] {
        m.ring(
            -Y * 3.895,
            X * (r * 4.5),
            Z * (r * 3.75),
            0.028,
            rgb(BRASS),
            GOLD,
            132,
        );
    }
    for j in 0..104 {
        let a = j as f32 * TAU / 104.;
        let p = v(4.5 * a.cos(), -3.95, 3.75 * a.sin());
        m.rod(
            p - polar(a) * 0.31,
            p + polar(a) * 0.31,
            0.033,
            rgb(0x622d1f),
            WOOD,
        );
    }
    for i in 0..6 {
        m.anim(2, i as f32 * 0.25);
        let p = v(0., -3.66, 0.);
        let color = rgb(if i % 2 == 0 { 0x9e1627 } else { 0x126065 });
        m.cuboid(p, v(0.5, 0.07, 0.21), rgb(0x181d23), MATTE);
        m.cuboid(p + Y * 0.21, v(0.43, 0.17, 0.182), color, WOOD);
        for x in [-0.31, 0.31] {
            for k in [-1., 1.] {
                let w = p + X * x - Y * 0.055 + Z * (0.206 * k);
                m.orb(w, v(0.116, 0.116, 0.034), rgb(0x21302f), MATTE, 12);
                m.ring(
                    w + Z * (k * 0.031),
                    X * 0.094,
                    Y * 0.094,
                    0.011,
                    rgb(BRASS),
                    GOLD,
                    13,
                );
                m.anim(3, i as f32 * 0.25);
                m.ball(w + Z * (k * 0.05), 0.023, rgb(IVORY), GOLD, 6);
                m.anim(2, i as f32 * 0.25);
            }
        }
        if i == 0 {
            m.frustum(
                p - X * 0.04 + Y * 0.38,
                p - X * 0.04 + Y * 0.63,
                0.05,
                0.1,
                rgb(BRASS),
                GOLD,
                10,
            );
            m.light(p + X * 0.5 + Y * 0.26, 0.38, rgb(0xffd487));
            m.cuboid(p + Y * 0.49 - X * 0.28, v(0.135, 0.09, 0.17), color, MATTE);
            m.cuboid(
                p + Y * 0.599 - X * 0.28,
                v(0.21, 0.026, 0.2),
                rgb(BRASS),
                GOLD,
            );
        } else {
            for j in -2..=2 {
                m.cuboid(
                    p + X * (j as f32 * 0.16) + Y * 0.235,
                    v(0.055, 0.084, 0.188),
                    rgb(IVORY),
                    LAMP,
                );
            }
            m.cuboid(p + Y * 0.398, v(0.48, 0.037, 0.216), rgb(BRASS), GOLD);
        }
    }
    m.anim(0, 0.);
    let bridge = v(-4.48, -3.91, 0.);
    for j in 0..19 {
        let arch = |k: i32| bridge + Y * 0.16 + face(k as f32 * PI / 19.) * 0.79;
        let a = arch(j);
        let b = arch(j + 1);
        m.rod(a, b, 0.112, rgb(0x7e4033), MATTE);
        m.rod(a + Z * 0.13, b + Z * 0.13, 0.024, rgb(IVORY), LAMP);
    }
}

fn observatory(m: &mut Mesh) {
    let brass = rgb(0x896244);
    let c = v(0., 4.98, -7.9);
    for j in -9..=9 {
        let f = j as f32 / 9.;
        let t = f * 1.46;
        let col = v(t.sin() * 15., -5.9, -t.cos() * 12.);
        m.rod(col, col + Y * 8.38, 0.094, brass, GOLD);
        let mut prev = col + Y * 8.38;
        for i in 1..=26 {
            let a = i as f32 / 26.;
            let p = v(
                col.x * (1. - a * a),
                2.48 + 6.7 * a.sin() * 1.26,
                col.z * (1. - a * a),
            );
            m.rod(prev, p, 0.052, brass, GOLD);
            prev = p;
        }
        let length = m.rand(1.16, 4.35);
        let p = v(t.sin() * 13., 8.62 - length, col.z + 0.3);
        m.rod(p, p + Y * length, 0.012, rgb(BRASS), GOLD);
        ornament(m, p - Y * 0.21, 0.24, (j + 9) as usize);
    }
    for level in [0.0f32, 1.48, 2.93, 4.43, 5.21] {
        let r = (1. - level * level * 0.015).max(0.4);
        let loc = |k: i32| {
            let t = k as f32 / 78. * 1.58;
            v(t.sin() * 15. * r, 2.48 + level, -t.cos() * 12. * r)
        };
        for j in -78..78 {
            let p = loc(j);
            let q = loc(j + 1);
            m.rod(p, q, 0.033, rgb(0x6f4d37), GOLD);
            if level == 0.0 || level > 4. {
                m.rod(p - Y * 0.11, q - Y * 0.11, 0.014, rgb(BRASS), GOLD);
                if j % 4 == 0 {
                    m.light(p - Y * 0.166, 0.14, rgb(IVORY));
                }
            }
        }
    }
    for j in 0..9 {
        let r = 1.18 + j as f32 * 0.83;
        for k in 0..104 {
            let point = |i: i32| c + face(PI + i as f32 * PI / 104.) * r + Y * (0.12 * r);
            m.rod(
                point(k),
                point(k + 1),
                if j % 3 == 0 { 0.022 } else { 0.009 },
                brass,
                GOLD,
            );
            if k % 5 == 0 {
                m.anim(1, k as f32);
                m.glint(point(k), 0.205, rgb(0xffd886));
                m.anim(0, 0.);
            }
        }
    }
    for _ in 0..660 {
        let p = v(m.rand(-22., 22.), m.rand(-8., 12.), m.rand(-13., -6.));
        let size = m.rand(0.029, 0.128);
        m.anim(4, p.y);
        m.light(p, size, rgb(0xbed7fa));
    }
    m.anim(0, 0.);
}

fn foreground(m: &mut Mesh) {
    for side in [-1., 1.] {
        for i in 0..15 {
            let p = v(side * m.rand(4.8, 8.4), -3.32, m.rand(3.2, 5.4));
            let s = m.rand(0.16, 0.51);
            let color = rgb([SCARLET, GREEN, 0x732030, 0xe9bc7d][i % 4]);
            m.cuboid(p, v(s, s, s), color, VELVET);
            m.cuboid(p, v(s * 0.12, s * 1.02, s * 1.02), rgb(BRASS), GOLD);
            m.cuboid(p, v(s * 1.02, s * 1.02, s * 0.12), rgb(BRASS), GOLD);
            for k in [-1., 1.] {
                m.ring(
                    p + Y * (1.16 * s) + X * (0.2 * k * s),
                    X * 0.22 * s,
                    Y * 0.16 * s,
                    0.02,
                    rgb(IVORY),
                    GOLD,
                    12,
                );
            }
        }
        for k in 0..4 {
            let p = v(side * (5.4 + k as f32 * 0.35), -3.41, 4.75);
            let top = p + Y * m.rand(1.12, 1.87);
            m.rod(p, top, 0.097, rgb(0xffebce), MATTE);
            m.orb(top + Y * 0.13, v(0.053, 0.144, 0.055), rgb(IVORY), LAMP, 9);
            m.light(top + Y * 0.15, 0.86, rgb(0xfb8123));
        }
        for j in 0..27 {
            let p = v(side * m.rand(6.26, 8.71), 3.78, m.rand(4., 6.));
            let q = p + v(-side * m.rand(0.28, 1.44), m.rand(-1.37, -0.22), 0.);
            spray(m, p, q, 0.215, 0.06);
            if j % 5 == 0 {
                ornament(m, q - Y * 0.31, 0.21, j % 12);
            }
        }
    }
}

pub fn model(m: &mut Mesh) {
    m.stars(820);
    observatory(m);
    village(m);
    m.panel(-Y * 4.16, X * 30., Z * 6.9, rgb(0x39425a), MATTE);
    evergreen(m);
    strings(m);
    train(m);
    foreground(m);
}
