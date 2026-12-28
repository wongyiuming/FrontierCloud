//! A riverside night market seen through the opening in the screen.
//! Recessed tiers catch warm light from below the eaves.
use super::*;

fn pavilion(m: &mut Mesh, base: V, s: f32, tiers: usize) {
    let beam = rgb(0x45121b);
    let roof = rgb(0x130f1e);
    m.cuboid(
        base - Y * 0.814,
        v(0.82 * s, 0.818, 0.525 * s),
        rgb(0x1a0b14),
        WOOD,
    );
    for k in 0..tiers {
        let p = base + Y * (k as f32 * s * 1.08);
        let w = s * (1. - k as f32 * 0.079);
        m.cuboid(
            p + Y * (s * 0.461),
            v(0.765 * w, 0.466 * s, 0.47 * w),
            beam,
            WOOD,
        );
        let win = p + v(0., 0.478 * s, 0.5 * w);
        for i in -5..=5 {
            let at = win + X * (i as f32 * 0.125 * w);
            let tint = rgb(0xff762b) * m.rand(0.15, 0.55);
            m.panel(at, X * (0.039 * w), Y * (s * 0.244), tint, LAMP);
            if i % 3 == 0 {
                m.light(at, s * 0.565, tint * 0.31);
            }
        }
        m.rod(
            win + v(-0.692 * w, 0.088 * s, 0.01),
            win + v(0.692 * w, 0.088 * s, 0.01),
            0.021 * s,
            beam,
            WOOD,
        );
        for side in [-1., 1.] {
            let eave = p + Y * (0.867 * s);
            let lip = |u: f32| {
                eave + v(
                    side * u * w * 1.291,
                    (0.418 * u.powi(6) - 0.12 * u) * s,
                    0.797 * w,
                )
            };
            let spine = |u: f32| {
                eave + v(
                    side * u * w * 0.354,
                    (0.469 + 0.139 * u.powi(6)) * s,
                    -0.019,
                )
            };
            for j in 0..18 {
                let l = j as f32 / 18.;
                let r = (j + 1) as f32 / 18.;
                m.quad(lip(l), lip(r), spine(r), spine(l), roof, MATTE);
                m.rod(lip(l), spine(l), 0.012 * s, rgb(0x2b1625), MATTE);
                m.rod(lip(l), lip(r), 0.015 * s, rgb(0xb54519), LAMP);
                m.rod(spine(l), spine(r), 0.018 * s, rgb(BRASS), WOOD);
            }
            let finial = lip(1.);
            m.ball(finial, 0.046 * s, rgb(0xc97725), LAMP, 7);
            let lamp = lip(0.83) - Y * (0.311 * s);
            m.rod(lip(0.83), lamp, 0.011 * s, beam, WOOD);
            m.orb(lamp, v(0.082, 0.124, 0.087) * s, rgb(0xe3310d), SILK, 9);
            m.light(lamp + Z * (s * 0.11), s * 0.612, rgb(0xe43510) * 0.35);
        }
    }
    let peak = base + Y * (tiers as f32 + 0.36) * s * 1.08;
    m.frustum(
        peak - Y * (s * 0.12),
        peak + Y * (s * 0.69),
        s * 0.097,
        s * 0.012,
        rgb(0x421920),
        MATTE,
        8,
    );
}

fn bridge(m: &mut Mesh, side: f32) {
    let rail = rgb(0x631f15);
    for j in 0..4 {
        let p = v((4.353 + j as f32 * 3.45) * side, -5.128, -5.5);
        let arch = |t: f32| p + v(1.725 * (t * PI).cos(), 1.564 * (t * PI).sin(), 0.);
        let rim = |u: f32| v(arch(u).x, -3.384, p.z);
        for k in 0..28 {
            let a = k as f32 / 28.;
            let b = (k + 1) as f32 / 28.;
            m.quad(arch(a), arch(b), rim(b), rim(a), rgb(0x1f0f16), WOOD);
            m.rod(arch(a), arch(b), 0.021, rail, LAMP);
            if k % 2 == 0 {
                let q = arch(a) + Z * 0.054;
                m.ball(q, 0.026, rgb(0xd6440d), LAMP, 6);
            }
        }
        let above = p + Y * 1.72;
        for i in -5..=5 {
            let start = above + X * (0.317 * i as f32);
            let end = start + Y * 0.36;
            m.rod(start, end, 0.023, rail, WOOD);
            if i % 2 == 0 {
                m.ball(end, 0.052, rgb(0xe68836), LAMP, 7);
                m.light(end + Z * 0.042, 0.44, rgb(0xff5816) * 0.41);
            }
        }
        let beam = above + Y * 0.241;
        m.rod(beam - X * 1.727, beam + X * 1.727, 0.023, rail, WOOD);
        m.rod(
            above - X * 1.727,
            above + X * 1.727,
            0.05,
            rgb(0x9b3d12),
            LAMP,
        );
    }
}

fn screen(m: &mut Mesh, side: f32) {
    let rail = rgb(0x420613);
    for i in 0..7 {
        let x = side * (6.693 + i as f32 * 0.62);
        let p = v(x, 0., 4.15);
        m.cuboid(p, v(0.028, 5.1, 0.045), rail, WOOD);
        for j in 0..9 {
            let b = p + v(0.311 * side, j as f32 - 3.49, 0.);
            for k in 0..4 {
                let at = |a: i32| b + face(a as f32 * PI * 0.5).scale(v(0.311, 0.47, 0.));
                m.rod(at(k), at(k + 1), 0.019, rail, WOOD);
            }
            m.ring(b, X * 0.081, Y * 0.081, 0.018, rgb(0x713013), WOOD, 10);
        }
    }
}

pub(super) fn night(m: &mut Mesh) {
    for side in [-1., 1.] {
        for i in 0..9 {
            let p = v((7.82 + i as f32 * 2.32) * side, -5.488, -10.61);
            let s = m.rand(0.64, 1.011);
            pavilion(m, p, s, if i % 3 == 1 { 3 } else { 1 });
        }
        let tower = v((8.34 + 0.45 * side) * side, -4.892, -7.22);
        pavilion(m, tower, 1.023, 4);
        bridge(m, side);
        screen(m, side);
        for i in 0..4 {
            let r = if i == 0 { 0.468 } else { 0.282 };
            let p = v(
                side * (6.012 + 1.139 * i as f32),
                2.9 + 0.415 * side - 0.618 * (i as f32 * 2.3).sin(),
                1.76,
            );
            super::display::palace(m, p, p + Y * 5., r);
        }
        for _ in 0..84 {
            let p = v(
                side * m.rand(4.9, 13.),
                m.rand(-3.61, 4.6),
                m.rand(-3.6, 3.8),
            );
            let r = m.rand(0.081, 0.338);
            let hue = rgb(0xff7024) * m.rand(0.163, 0.403);
            m.anim(1, p.x);
            m.panel(p, X * r, Y * r, hue, 16.);
        }
        m.anim(0, 0.);
    }
}

pub(super) fn school(m: &mut Mesh) {
    for i in 0..13 {
        let phase = (i as f32 + m.rand(-0.08, 0.08)) / 13.;
        let s = m.rand(0.047, 0.077);
        let c = rgb([0xea4213, 0x219683, 0xfb881b, 0xba131c][i % 4]);
        m.anim(6, phase);
        let origin = V::default();
        m.orb(origin, v(2.61, 1.21, 1.07) * s, c, SILK, 14);
        for dir in [-1., 1.] {
            m.tri(
                X * (1.48 * s),
                v(4.47, 1.91 * dir, 0.) * s,
                v(3.32, 0., 0.228) * s,
                c,
                GOLD,
            );
            m.rod(
                X * (2.31 * s),
                v(4.47, 1.91 * dir, 0.) * s,
                s * 0.096,
                rgb(GOLDEN),
                GOLD,
            );
        }
        m.ball(v(-1.31, 0.24, 0.957) * s, 0.36 * s, rgb(INK), MATTE, 7);
        m.ring(
            -X * (0.716 * s),
            Y * (1.187 * s),
            Z * (1.03 * s),
            s * 0.091,
            rgb(GOLDEN),
            GOLD,
            12,
        );
        m.light(origin, 5.6 * s, c * 0.25);
    }
    m.anim(0, 0.);
}

pub(super) fn accents(m: &mut Mesh) {
    for j in 0..6 {
        let center = v(
            [-10.03, 8.5, -7.04, 9.91, -11.24, 7.13][j],
            3.16 + 1.53 * (j as f32 * 6.93).sin(),
            -9.73,
        );
        let hue = rgb([0xf6776a, 0xffb939, 0xf97337, 0x58dddc, 0xf59e41, 0xff9761][j]);
        for k in 0..134 {
            m.anim(10, j as f32 * 1000. + k as f32);
            m.light(center, 0.086, hue);
        }
    }
    for _ in 0..106 {
        let p = v(m.rand(-12., 12.), m.rand(-4.2, 5.7), m.rand(-3., 3.));
        let r = m.rand(0.015, 0.046);
        let c = rgb(if p.z > 1.1 { 0xf24435 } else { 0xbd0e23 });
        m.anim(11, p.y);
        m.orb(p, v(1., 0.61, 0.48) * r, c, GOLD, 6);
    }
    m.anim(0, 0.);
}
