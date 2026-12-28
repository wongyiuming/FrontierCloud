//! A spruce and a crown of lights on a snowy mountain lake.
use super::*;
mod terrain;

const IVORY: u32 = 0xffefbc;
const HONEY: u32 = 0xffba52;
const PINE_GREEN: u32 = 0x23784a;
const NIGHT: u32 = 0x0e2c1c;
const RUBY: u32 = 0xc31434;
const GILT: u32 = 0xfeca64;
const ROOT: f32 = -3.24;
const HEIGHT: f32 = 5.88;
const FOOT: f32 = -2.68;

fn night(m: &mut Mesh) {
    m.stars(466);
    for n in 0..3 {
        let k = n as f32;
        m.anim(13, k);
        let start = m.base();
        for h in [-0.11, 0.64] {
            for i in 0..=512 {
                let x = i as f32 / 80. - 3.2;
                let col = rgb([0x2df8df, 0x1ed6bc, 0x3147af][n]) * (1. - k * 0.23);
                m.point(V::default(), Z, col, 13., x, h);
            }
        }
        m.grid(start, 512, 1);
    }

    // Narrow glints in the distance, soft large flakes near the lens.
    for i in 0..1680 {
        let z = match i {
            0..=126 => m.rand(4., 10.),
            127..=486 => m.rand(-4., 3.9),
            _ => m.rand(-17., -5.),
        };
        let p = v(m.rand(-15., 15.), m.rand(-8., 12.), z);
        let r = m.rand(0.015, 0.087) * if z > 4. { 1.7 } else { 1. };
        let energy = m.rand(0.39, 1.14);
        m.anim(4, p.y);
        m.panel(p, X * r, Y * r, rgb(0xe8f8ff) * energy, 16.);
    }
    m.anim(0, 0.);
}

fn radius(t: f32) -> f32 {
    1.96 * (1. - t).max(0.).powf(0.858) + 0.058
}

// Each bough has a curved spine, alternating shoots and fans of needles.
// The varying spread and stagger keep the edges irregular as the tree turns.
fn fir(m: &mut Mesh) {
    m.anim(2, 0.);
    m.frustum(Y * ROOT, Y * 3.06, 0.119, 0.026, rgb(0x4b2d1b), WOOD, 12);
    for layer in 0..21 {
        let h = layer as f32 / 21.;
        let branches = 20 - layer / 2;
        let root = Y * (FOOT + h * HEIGHT + 0.39 * (1. - h));
        for j in 0..branches {
            let theta =
                (j as f32 + m.rand(-0.21, 0.21)) * TAU / branches as f32 + layer as f32 * 2.4;
            let out = polar(theta);
            let across = Y.cross(out);
            let length = radius(h) * m.rand(0.84, 1.06);
            let lift = m.rand(-0.16, 0.16);
            let bend = m.rand(-0.16, 0.16);
            let stem = |t: f32| {
                let sag = (-0.84 * t + 0.54 * t.powi(4)) * (1. - h) + lift * t;
                root + out * (length * t) + Y * sag + across * (bend * t * t)
            };
            let start = stem(0.07);
            let end = stem(0.82);
            m.frustum(start, end, 0.034, 0.006, rgb(NIGHT), MATTE, 3);
            let tint = rgb(PINE_GREEN).mix(rgb(0x96ab63), m.rand(0., 0.51));
            let reach = (1. - h * 0.72) * m.rand(0.88, 1.13);
            for k in 0..9 {
                let f = (k as f32 + 0.5) / 9.;
                let a = stem(f);
                let size = reach * (0.55 - 0.34 * f);
                for side in [-1., 1.] {
                    let b = a
                        + (out * m.rand(0.5, 0.85)
                            + across * (side * m.rand(0.55, 1.04))
                            + Y * m.rand(-0.41, 0.56))
                            * size;
                    let dir = (b - a).unit();
                    let right = dir.cross(Y).unit();
                    let c = rgb(NIGHT).mix(tint, f * f * m.rand(0.53, 1.38));
                    m.tri(
                        a,
                        b + right * (0.27 * size),
                        b - right * (0.27 * size),
                        c * 0.56,
                        PINE,
                    );
                    for q in 0..7 {
                        let u = (q as f32 + 0.2) / 7.;
                        let heel = a.mix(b, u);
                        let extent = size * (0.93 - u * 0.54);
                        let s = if q % 2 == 0 { 1. } else { -1. };
                        let tip = heel
                            + (dir * m.rand(0.35, 0.84)
                                + right * (s * m.rand(0.24, 0.73))
                                + Y * m.rand(-0.4, 0.69))
                                * extent;
                        let snow = f > 0.52 && m.random() < 0.055;
                        let tone = if snow {
                            rgb(0x8dbfba)
                        } else {
                            c * m.rand(0.54, 1.36)
                        };
                        m.tri(
                            heel,
                            heel + right * (extent * s * 0.24) + Y * (extent * 0.088),
                            tip,
                            tone,
                            PINE,
                        );
                    }
                }
            }
        }
    }
    // Tiny loose lights trace the branches; only a few are large enough
    // to produce diffraction stars.
    for i in 0..6550 {
        let h = 1. - m.random().sqrt();
        let r = radius(h) * m.rand(0.55, 1.14);
        let p = polar(m.rand(0., TAU)) * r + Y * (FOOT + h * HEIGHT + m.rand(-0.087, 0.106));
        let k = m.random();
        let shade = rgb(IVORY).mix(rgb([0x7cffe5, 0xff923b, 0xffdd84, 0xf0ffef][i % 4]), k);
        m.anim(3, k * TAU);
        let size = m.rand(0.022, 0.071);
        m.light(p, size, shade * 1.29);
        if i % 38 == 0 {
            m.glint(p, size * 2.83, shade * 0.62);
            m.light(p, size * 3.84, shade * 0.36);
        }
    }
}

fn baubles(m: &mut Mesh) {
    let colors = [
        0xe0a240, RUBY, 0x95c5de, 0xe8c270, 0x167b78, 0xe8e4da, 0xad1339,
    ];
    for i in 0..102 {
        let h = 0.018 + 0.922 * (i as f32 / 102.).powf(1.34);
        let a = i as f32 * 2.39996;
        let r = m.rand(0.058, 0.159) * (1. - h * 0.48);
        let dir = polar(a);
        let p = dir * (radius(h) * m.rand(0.86, 1.057) + r * 0.52) + Y * (FOOT + h * HEIGHT);
        m.anim(2, 0.);
        m.rod(
            p + Y * r,
            p + Y * (r * 2.32) - dir * r,
            0.004,
            rgb(GILT),
            GOLD,
        );
        m.frustum(
            p + Y * (0.91 * r),
            p + Y * (1.24 * r),
            0.25 * r,
            0.19 * r,
            rgb(GILT),
            GOLD,
            8,
        );
        let tint = rgb(colors[i % colors.len()]);
        m.ball(p, r, tint, GLASS, 14);
        if i % 4 == 0 {
            for side in [-1., 1.] {
                m.ring(
                    p + Y * (r * 0.22 * side),
                    X * (r * 0.98),
                    Z * (r * 0.98),
                    0.006,
                    rgb(IVORY),
                    GOLD,
                    12,
                );
            }
        }
        if i % 5 == 0 {
            m.anim(3, a);
            m.glint(p + dir * r + Y * (0.34 * r), r * 0.68, rgb(IVORY));
        }
    }
}

fn lights(m: &mut Mesh) {
    let mut prev = V::default();
    for i in 0..=1280 {
        let u = i as f32 / 1280.;
        let h = 0.015 + u * 0.91;
        let a = TAU * (7.1 * u - 0.06);
        let center = polar(a) * (radius(h) + 0.201 + 0.041 * (a * 4.).cos())
            + Y * (FOOT + h * HEIGHT + 0.046 * (a * 3.).sin());
        if i > 0 {
            m.anim(2, 0.);
            m.rod(prev, center, 0.009, rgb(0xffd278), LAMP);
        }
        prev = center;
        let p = center
            + v(
                m.rand(-0.023, 0.023),
                m.rand(-0.032, 0.032),
                m.rand(-0.023, 0.023),
            );
        let tint = rgb(HONEY).mix(rgb(IVORY), m.random()) * (1. - 0.48 * h);
        m.anim(3, a);
        m.light(p, 0.078, tint * 0.56);
        if i % 4 == 0 {
            m.light(p, 0.166, tint * 0.37);
            m.glint(p, 0.081, tint * 0.48);
        }
        if i % 21 == 0 {
            m.light(p, 0.34, tint * 0.77);
            m.glint(p, 0.173, tint * 0.83);
        }
    }
}

fn crown(m: &mut Mesh) {
    let p = Y * 3.43;
    m.anim(2, 0.);
    let point =
        |i: i32| face(i as f32 * PI / 5. + PI * 0.5) * if i % 2 == 0 { 0.456 } else { 0.214 };
    for i in 0..10 {
        let a = p + point(i);
        let b = p + point(i + 1);
        for s in [-1., 1.] {
            let c = rgb([0xffeb9d, 0xffc249, 0xffdf6b, 0xfff5cf][(i % 4) as usize]);
            m.tri(a, b, p + Z * (0.149 * s), c, LAMP);
        }
        m.rod(a, b, 0.009, rgb(0xffefc9), LAMP);
    }
    m.anim(1, 0.47);
    let p = p + Y * 0.04;
    m.light(p + Z * 0.27, 1.27, rgb(0xff9839) * 1.51);
    m.light(p + Z * 0.18, 0.68, rgb(0xffd072) * 0.72);
    m.glint(p + Z * 0.18, 0.83, rgb(IVORY) * 0.25);
}

fn parcel(m: &mut Mesh, pos: V, size: f32, tint: V, ribbon: V, angle: f32) {
    let right = polar(angle);
    let front = right.cross(Y);
    let stem = size * m.rand(0.72, 1.03);
    // A soft contact shadow extends away from the warm pool below the tree.
    let bias = pos - Y * ROOT;
    m.panel(
        pos + bias * (size * 0.19),
        right * (size * 2.55),
        front * (size * 2.55),
        rgb(0x080e1c),
        15.,
    );
    let lid = pos + Y * (stem * 2.);
    let center = pos + Y * stem;
    for (axis, along) in [(front, right), (right, -front)] {
        for side in [-1., 1.] {
            let edge = axis * (size * side);
            let u = along * size;
            m.panel(center + edge, u, Y * stem, tint * 0.87, VELVET);
            m.panel(
                lid + edge * 1.043 - Y * (size * 0.136),
                u * 1.043,
                Y * (size * 0.14),
                tint,
                VELVET,
            );
            m.panel(center + edge * 1.051, u * 0.164, Y * stem, ribbon, SILK);
        }
    }
    m.panel(
        lid,
        right * (size * 1.05),
        front * (size * 1.05),
        tint,
        VELVET,
    );
    for (i, (a, b)) in [(right, front), (front, right)].into_iter().enumerate() {
        m.panel(
            lid + Y * (size * (0.009 + 0.008 * i as f32)),
            a * (1.06 * size),
            b * (size * 0.164),
            ribbon,
            SILK,
        );
    }
    for side in [-1., 1.] {
        let mut prev = lid;
        let span = front * (size * 0.128);
        for k in 1..=14 {
            let t = k as f32 / 14. * TAU;
            let reach = 0.42 * (1. - t.cos());
            let next = lid
                + right * (side * size * reach)
                + Y * (size * (0.07 + reach * 0.39 + 0.178 * t.sin()));
            m.quad(
                prev - span,
                prev + span,
                next + span,
                next - span,
                ribbon,
                SILK,
            );
            prev = next;
        }
    }
    m.ball(lid + Y * (size * 0.114), size * 0.159, ribbon, GOLD, 8);
}

fn gifts(m: &mut Mesh) {
    m.anim(2, 0.);
    let hues = [
        RUBY, 0x137951, 0xc42737, 0xeee3cb, 0xa21327, 0x004c38, 0x258363,
    ];
    for i in 0..17 {
        let a = (i as f32 + m.rand(-0.16, 0.16)) * TAU / 17.;
        let size = m.rand(0.157, 0.269);
        let p = Y * ROOT + polar(a) * m.rand(2.72, 2.98);
        let ribbon = rgb(if i % 7 == 3 { RUBY } else { GILT });
        let twist = m.rand(-0.81, 0.68) - a;
        parcel(m, p, size, rgb(hues[i % 7]), ribbon, twist);
        if i % 3 == 0 {
            let small = p - polar(a) * 0.49 + polar(a + PI * 0.5) * 0.242;
            parcel(
                m,
                small,
                size * 0.63,
                rgb(hues[(i + 2) % 7]),
                rgb(IVORY),
                twist + 0.7,
            );
        }
    }
}

pub fn model(m: &mut Mesh) {
    night(m);
    fir(m);
    baubles(m);
    lights(m);
    crown(m);
    gifts(m);
    terrain::landscape(m);
}
