use super::*;

const GILT: u32 = 0xffbc4c;
const MOON: u32 = 0xffebc2;
const PAINT: u32 = 0xab2630;
const JADE: u32 = 0x104b55;
const RED: u32 = 0xde211d;
const BRONZE: u32 = 0x954820;
const MIDNIGHT: u32 = 0x09172b;

// Fit twenty-five cross-sections to a gently undulating spine. Heat and
// articulation travel from the operculum to the two lobes of the caudal fin.
pub fn spine(t: f32) -> [V; 25] {
    std::array::from_fn(|index| {
        let s = index as f32 / 24.;
        let swing = (t * 14. - s * 5.4).sin();
        let drift = 0.16 * (t * 3.).sin();
        v(
            -3.86 + 7.98 * s + drift,
            0.73 + (s * TAU * 0.98 + 0.23).sin() * 0.79
                + (s * 4.2).sin() * 0.16
                + 0.12 * (t * 8.).cos()
                + 0.28 * s * s * swing,
            1.22 + 1.2 * (s * 5. + t * 2.).cos() + 1.14 * s * s * (t * 14. - s * 6.2).cos(),
        )
    })
}

fn size(u: f32) -> f32 {
    let broad = (u.max(0.).sqrt() * 2.78) * (1. - u.clamp(0., 1.)).powf(1.21);
    (broad + 0.08 + 0.095 * u).min(1.04)
}
fn hull(u: f32, a: f32, k: f32) -> V {
    let r = size(u) * k;
    v(5.71 * u, r * a.sin(), r * a.cos() * 0.78)
}
fn body(m: &mut Mesh) {
    m.anim(5, 0.);
    let first = m.base();
    for j in 0..=48 {
        let u = j as f32 / 48.;
        for i in 0..=46 {
            let w = i as f32 / 46.;
            let a = w * TAU;
            let pos = hull(u, a, 1.);
            let n = v(
                -(size(u + 0.005) - size(u - 0.005)) * 18.,
                a.sin(),
                a.cos() * 1.25,
            )
            .unit();
            let ivory = rgb(0xffbe61);
            let col = rgb(0xd62c0f).mix(ivory, (0.2 - a.sin()).clamp(0., 1.));
            m.point(pos, n, col, if u < 0.217 { SILK } else { SCALE }, u, w);
        }
    }
    m.grid(first, 46, 48);
    for j in 0..23 {
        let u = 0.228 + j as f32 * 0.031;
        let n = if j > 17 { 14 } else { 22 };
        for i in 0..n {
            let a = (i as f32 + if j % 2 == 0 { 0. } else { 0.5 }) * TAU / n as f32;
            let c = rgb(0xcb230f).mix(
                rgb(0xe97633),
                (0.27 - a.sin() + m.rand(-0.22, 0.38)).clamp(0., 1.),
            );
            let p = hull(u, a, 1.024);
            let angle = PI / n as f32;
            let mut prev = hull(u, a - angle, 1.022);
            for arc in 1..=6 {
                let theta = arc as f32 * PI / 6.;
                let step = u + theta.sin() * 0.037;
                let q = hull(step, a - angle * theta.cos(), 1.037);
                m.tri(p, prev, q, c, SCALE);
                m.rod(prev, q, 0.009, rgb(GILT), GOLD);
                prev = q;
            }
        }
        if j % 2 == 0 {
            for i in 0..20 {
                let t = i as f32 * TAU / 20.;
                m.rod(
                    hull(u, t, 1.04),
                    hull(u, t + TAU / 20., 1.04),
                    0.011,
                    rgb(BRONZE),
                    GOLD,
                );
            }
        }
    }
    for sign in [-1., 1.] {
        let eye = v(0.64, 0.13, sign * 0.68);
        for (dz, rad, col, mat) in [
            (0., 0.217, 0x9b2510, GOLD),
            (0.034, 0.195, GILT, LAMP),
            (0.052, 0.149, MIDNIGHT, GLASS),
            (0.083, 0.112, 0x090d14, MATTE),
        ] {
            m.orb(eye + Z * (sign * dz), v(rad, rad, 0.072), rgb(col), mat, 20);
        }
        m.ball(
            eye + v(-0.031, 0.04, 0.153 * sign),
            0.037,
            rgb(0xfffaf0),
            LAMP,
            8,
        );
        let mut p = v(1.18, 0.6, 0.);
        for i in 0..=23 {
            let a = i as f32 / 23. * PI - PI * 0.5;
            let q = hull(
                0.21 + 0.027 * a.cos(),
                if sign > 0. { a } else { PI - a },
                1.042,
            );
            if i > 0 {
                m.rod(p, q, 0.024, rgb(BRONZE), GOLD);
                m.rod(p - X * 0.063, q - X * 0.063, 0.013, rgb(GILT), LAMP);
            }
            p = q;
        }
        let mut prev = v(0.1, 0., sign * 0.18);
        for j in 1..=44 {
            let t = j as f32 / 44.;
            let q = v(
                0.11 + 1.19 * t - 0.44 * (t * TAU).sin(),
                -0.11 - 1.31 * t,
                sign * (0.15 + 0.83 * t),
            );
            m.rod(prev, q, 0.026 - 0.019 * t, rgb(GILT), LAMP);
            prev = q;
        }
    }
    m.ring(
        v(0., 0., 0.),
        Y * 0.102,
        Z * 0.112,
        0.042,
        rgb(0xff9c4e),
        GOLD,
        21,
    );
    for j in 0..3 {
        for sign in [-1., 1.] {
            let mut prev = v(0., 0., 0.);
            for i in 0..=20 {
                let u = i as f32 / 20.;
                let a = -0.56 + u * 1.03;
                let k = 0.159 + 0.014 * j as f32 + 0.014 * (u * 6.28).cos();
                let q = hull(k, if sign > 0. { a } else { PI - a }, 1.012);
                if i > 0 {
                    m.rod(prev, q, 0.009, rgb(0xeb983a), GOLD);
                }
                prev = q;
            }
        }
    }
    m.anim(0, 0.);
}

fn fin(m: &mut Mesh, origin: V, tip: V, sweep: V, thick: f32, col: V) {
    m.anim(5, 0.);
    let first = m.base();
    let pt = |u: f32, w: f32| {
        let lip = 0.94 + 0.038 * (u * PI * 8.).cos();
        origin
            + sweep * (u * (0.58 + 0.58 * w))
            + tip * (w * lip)
            + Y * (w * 0.22 * (u * PI).sin())
            + Z * (w * (w * 4. + u * 3.2).sin() * 0.19)
    };
    for j in 0..=13 {
        let w = j as f32 / 13.;
        for i in 0..=24 {
            let u = i as f32 / 24.;
            let a = pt(u, w);
            let n = (pt(u + 0.01, w) - a).cross(pt(u, w + 0.01) - a).unit();
            let c = col.mix(rgb(GILT), w * 0.23 + (0.07 * (TAU * 8. * u).cos()));
            m.point(a, n, c, FIN, u, w);
        }
    }
    m.grid(first, 24, 13);
    for i in 0..=12 {
        let u = i as f32 / 12.;
        let mut prev = pt(u, 0.);
        for j in 1..=11 {
            let q = pt(u, j as f32 / 11.);
            m.rod(
                prev,
                q,
                thick * if i % 12 == 0 { 1.9 } else { 0.61 },
                rgb(GILT),
                GOLD,
            );
            prev = q;
        }
    }
    for i in 0..32 {
        m.rod(
            pt(i as f32 / 32., 1.),
            pt((i + 1) as f32 / 32., 1.),
            thick,
            rgb(MOON),
            LAMP,
        );
    }
    m.anim(0, 0.);
}
fn koi(m: &mut Mesh) {
    body(m);
    fin(
        m,
        v(5.29, 0., 0.),
        v(2.29, 0.43, 0.11),
        v(-0.71, 1.31, 0.27),
        0.019,
        rgb(0xec3c16),
    );
    fin(
        m,
        v(5.26, 0., 0.),
        v(2.53, -1.19, 0.21),
        v(-0.76, 0.83, -0.06),
        0.016,
        rgb(0xed3621),
    );
    fin(
        m,
        v(1.69, 0.86, 0.),
        v(1.39, 0.74, -0.11),
        v(1.75, -0.52, 0.),
        0.012,
        rgb(0x009d99),
    );
    for sign in [-1., 1.] {
        fin(
            m,
            v(1.23, -0.12, sign * 0.66),
            v(1.42, -1.42, sign * 0.35),
            v(0.59, 0.65, sign * 0.22),
            0.011,
            rgb(0xef221f),
        );
        fin(
            m,
            v(3.2, -0.65, sign * 0.22),
            v(1.36, -0.71, sign * 0.35),
            v(0.62, 0.38, 0.),
            0.012,
            rgb(0x14868c),
        );
    }
    for i in 0..31 {
        let k = i as f32 / 31.;
        let p = v(0., 0., 0.);
        let scale = m.rand(0.036, 0.089);
        let color = rgb([0xf54b20, 0x50c6d6, 0xffaa32, 0xf78029][i % 4]);
        m.anim(6, k);
        m.orb(p, v(scale * 4., scale * 1.5, scale), color, SILK, 11);
        for d in [-1., 1.] {
            m.tri(
                X * (3.1 * scale),
                v(6., 2.5 * d, 0.) * scale,
                v(5., 0., 0.) * scale,
                color,
                LAMP,
            );
        }
        m.ball(
            v(-1.8, 0.35, 0.95) * scale,
            scale * 0.42,
            rgb(MIDNIGHT),
            MATTE,
            5,
        );
        m.light(p, scale * 6., color * 0.42);
    }
    m.anim(0, 0.);
}

fn lantern(m: &mut Mesh, p: V, r: f32, seed: f32, ornate: bool) {
    let gilt = rgb(GILT);
    let red = rgb(RED);
    m.anim(7, seed);
    m.rod(p + Y * r, p + Y * (4.7 * r), 0.018 * r, gilt, GOLD);
    m.orb(
        p,
        v(r, 1.15 * r, r),
        red,
        if ornate { PAPER } else { SILK },
        if ornate { 25 } else { 13 },
    );
    for sign in [-1., 1.] {
        let tip = p + Y * (r * sign);
        m.frustum(
            tip,
            tip + Y * (r * sign * 0.21),
            r * 0.53,
            r * 0.43,
            gilt,
            GOLD,
            13,
        );
        m.ring(
            tip,
            X * (r * 0.54),
            Z * (r * 0.54),
            0.031 * r,
            rgb(MOON),
            LAMP,
            20,
        );
    }
    if ornate {
        for j in 0..16 {
            let out = polar(j as f32 * PI / 8.);
            let mut prev = p - Y * r + out * (0.54 * r);
            for k in 1..=12 {
                let a = k as f32 / 12. * 2.0 - 1.;
                let q = p + Y * (1.16 * r * a.sin()) + out * (1.018 * r * a.cos());
                m.rod(prev, q, 0.019 * r, gilt, GOLD);
                prev = q;
            }
            let a = j as f32 * TAU / 16.;
            let pe = p + polar(a) * r;
            for k in [-1., 1.] {
                let corner = p + polar(a + 0.194) * r + Y * (0.31 * r * k);
                m.rod(pe, corner, 0.019 * r, gilt, GOLD);
                m.rod(corner, p + polar(a + 0.39) * r, 0.019 * r, gilt, GOLD);
            }
        }
    }
    m.light(p + Z * r, r * 1.87, rgb(0xff5411) * 0.36);
    m.anim(8, seed);
    let cap = p - Y * (r * 1.69);
    m.rod(p - Y * r, cap, 0.047 * r, gilt, GOLD);
    m.ball(cap, r * 0.125, rgb(0x04ac99), GLASS, 8);
    for k in -4..=4 {
        let off = k as f32 * r * 0.03;
        let tip = cap + X * off - Y * (r * 0.11);
        m.rod(
            tip,
            tip - Y * (r * (0.65 + 0.08 * seed.sin())) + X * off,
            r * 0.021,
            if k % 2 == 0 { gilt } else { red },
            SILK,
        );
    }
    m.anim(0, 0.);
}

fn house(m: &mut Mesh, p: V, r: f32, levels: usize) {
    let red = rgb(0x661c26);
    let tile = rgb(JADE);
    for j in 0..levels {
        let w = r * (1. - j as f32 * 0.073);
        let base = p + Y * (j as f32 * r * 1.1);
        let roof = base + Y * (0.96 * r);
        m.cuboid(
            base + Y * (0.46 * r),
            v(0.79 * w, 0.47 * r, 0.42 * w),
            red,
            WOOD,
        );
        for i in -4..=4 {
            let x = i as f32 * w * 0.175;
            let front = base + X * x + Z * (0.447 * w);
            let light = rgb(0xff9c44) * m.rand(0.42, 0.9);
            m.panel(
                front + Y * (r * 0.53),
                X * (0.056 * w),
                Y * (r * 0.25),
                light,
                LAMP,
            );
            m.rod(
                front + Z * 0.02 + Y * (0.58 * r) - X * (0.076 * w),
                front + Z * 0.02 + Y * (0.58 * r) + X * (0.076 * w),
                0.012 * w,
                red,
                MATTE,
            );
            m.rod(
                front + Y * (r * 0.66),
                front + Y * (r * 0.93),
                0.014 * w,
                rgb(BRONZE),
                GOLD,
            );
        }
        for k in [-1., 1.] {
            let mut a = roof + Z * (w * 0.65);
            let mut b = roof + Y * (r * 0.57);
            for i in 1..=19 {
                let t = i as f32 / 19.;
                let x = k * t * w * 1.28;
                let q = roof + X * x + Z * (w * 0.65) + Y * (r * (0.47 * t.powi(6) - 0.18 * t));
                let top = roof + X * (x * 0.39) + Y * (r * (0.57 + 0.083 * t.powi(6)));
                m.quad(a, q, top, b, tile, MATTE);
                m.rod(q, top, 0.018 * w, rgb(0x407d82), MATTE);
                m.rod(a, q, 0.033 * r, rgb(GILT) * 0.62, LAMP);
                m.rod(a - Y * 0.068 * r, q - Y * 0.068 * r, 0.03 * r, red, WOOD);
                m.rod(b, top, 0.026 * r, rgb(GILT), GOLD);
                a = q;
                b = top;
            }
            m.ball(a + Y * 0.038 * r, 0.067 * r, rgb(MOON), LAMP, 6);
            if levels > 1 {
                lantern(
                    m,
                    roof + v(k * w, 0., 0.69 * w) - Y * (r * 0.24),
                    r * 0.125,
                    xphase(p),
                    false,
                );
            }
        }
    }
}
fn xphase(p: V) -> f32 {
    p.x * 0.181 + p.y * 0.14
}
fn market(m: &mut Mesh) {
    for j in -16..=16 {
        let h = (j as f32 * 8.9).sin() * 0.38 + 1.13;
        let p = v(2.82 * j as f32, -4.1, -19.);
        house(m, p, h, if j % 3 == 0 { 3 } else { 1 });
    }
    for i in -7i32..=7 {
        let p = v(2.36 * i as f32, -3.21, -9. + i.abs() as f32 * 0.39);
        let s = if i.abs() == 3 { 1.39 } else { 0.86 };
        house(
            m,
            p,
            s,
            if i.abs() == 3 {
                4
            } else if i % 3 == 0 {
                2
            } else {
                1
            },
        );
    }
    for i in -3..=3 {
        let p = v(i as f32 * 4.14, -2.85, -5.);
        let at = |j: i32| {
            p + X * (2.07 * (PI * j as f32 / 29.).cos()) + Y * (1.18 * (PI * j as f32 / 29.).sin())
        };
        for j in 0..29 {
            let a = at(j);
            let b = at(j + 1);
            let a1 = v(a.x, -1.03, a.z);
            let b1 = v(b.x, -1.03, b.z);
            m.quad(a, b, b1, a1, rgb(0x451e2a), WOOD);
            m.rod(a, b, 0.038, rgb(0xff9635), LAMP);
            m.rod(a1, b1, 0.06, rgb(BRONZE), GOLD);
            m.rod(
                a1 - Y * 0.104 + Z * 0.019,
                b1 - Y * 0.104 + Z * 0.019,
                0.022,
                rgb(GILT),
                GOLD,
            );
            if j % 5 == 0 && (a1 - a).length() > 0.6 {
                m.rod(
                    a + Z * 0.024 + Y * 0.081,
                    a1 + Z * 0.024 - Y * 0.138,
                    0.017,
                    rgb(BRONZE),
                    WOOD,
                );
            }
            if j % 2 == 0 {
                let top = a1 + Y * 0.29;
                m.rod(a1, top, 0.029, rgb(BRONZE), WOOD);
                m.ball(top, 0.052, rgb(GILT), LAMP, 6);
            }
        }
    }
    for j in 0..13 {
        let a = j as f32 * TAU / 13.;
        let base = v(a.cos() * 4.2, -1.44 + 0.16 * (a * 3.).sin(), -3.53);
        m.rod(base, base + Y * 0.38, 0.01, rgb(BRONZE), WOOD);
        lantern(m, base, 0.092, xphase(base), false);
    }
    for side in [-1., 1.] {
        let p = v(side * 4.72, -2.37, -1.);
        m.rod(p, p + Y * 4.84, 0.065, rgb(PAINT), WOOD);
        m.rod(
            p + Y * 4.71 + X * (0.32 * side),
            p + Y * 4.71 - X * (0.69 * side),
            0.041,
            rgb(BRONZE),
            WOOD,
        );
        lantern(m, p + Y * 3.9 - X * (side * 0.48), 0.29, side, true);
    }
}

fn screen(m: &mut Mesh, side: f32) {
    let wood = rgb(0x561420);
    let depth = 5.2;
    for i in 0..14 {
        let x = side * (6.0 + i as f32 * 0.49);
        m.cuboid(v(x, 0., depth), v(0.035, 5., 0.06), wood, WOOD);
        for j in -7..=7 {
            let c = v(x + 0.24, 0.62 * j as f32, depth + 0.1);
            let mut p = c + X * 0.24;
            for m1 in 1..=4 {
                let a = m1 as f32 * PI * 0.5;
                let q = c + face(a).scale(v(0.24, 0.31, 0.));
                m.rod(p, q, 0.022, wood, WOOD);
                p = q;
            }
            m.ring(c, X * 0.062, Y * 0.062, 0.014, rgb(BRONZE), GOLD, 8);
        }
    }
    for i in 0..8 {
        let p = v(
            (5.31 + i as f32 * 0.84) * side,
            2.19 + 0.38 * (i as f32 * 3.1).sin(),
            4.16,
        );
        lantern(m, p, if i == 0 { 0.685 } else { 0.389 }, xphase(p), true);
    }
    for j in 0..8 {
        let root = v(7.36 * side, 3.56 - j as f32 * 0.064, 4.76);
        let mut p = root;
        for k in 1..=12 {
            let f = k as f32 / 12.;
            let q = root
                + X * (-side * f * (1.6 + 0.447 * j as f32))
                + Y * (f * (0.86 - 0.22 * j as f32) + 0.069 * (k as f32 * 2.4).cos());
            m.anim(9, j as f32);
            m.rod(p, q, 0.046 - 0.034 * f, rgb(0x47302e), WOOD);
            if k % 2 == 0 {
                let bud = q + Y * m.rand(-0.116, 0.15) + Z * 0.2;
                let r = m.rand(0.031, 0.078);
                for i in 0..5 {
                    m.orb(
                        bud + face(i as f32 * TAU / 5.) * r,
                        v(r, r * 0.79, r * 0.51),
                        rgb(if j % 3 == 0 { 0xff929a } else { 0xe82240 }),
                        SILK,
                        6,
                    );
                }
                m.ball(bud + Z * r, r * 0.46, rgb(MOON), LAMP, 5);
            }
            p = q;
        }
    }
    m.anim(0, 0.);
}
fn fireworks(m: &mut Mesh) {
    for j in 0..6 {
        let center = v(
            [-7., 7., -1.9, 5.1, -10., 10.][j],
            4.45 + (j as f32 * 6.93).sin(),
            -11.,
        );
        let hue = rgb([0xf6776a, 0xffb939, 0xf97337, 0x58dddc, 0xf59e41, 0xff9761][j]);
        for k in 0..134 {
            m.anim(10, j as f32 * 1000. + k as f32);
            m.light(center, 0.105, hue);
        }
    }
    for _ in 0..156 {
        let p = v(m.rand(-12., 12.), m.rand(-4., 6.), m.rand(-2., 6.));
        m.anim(11, p.y);
        m.orb(p, v(0.052, 0.028, 0.014), rgb(0xfc5c65), SILK, 5);
    }
    m.anim(0, 0.);
}
pub fn model(m: &mut Mesh) {
    m.stars(680);
    fireworks(m);
    market(m);
    koi(m);
    for side in [-1., 1.] {
        screen(m, side);
    }
}
