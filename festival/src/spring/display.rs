//! Turned lacquer and metal parts, woven knots, openwork and pendants.
use super::*;

// One continuous turned surface. A section may change both material and
// radius, including inward steps, overhangs and the edge of the tabletop.
fn turned(m: &mut Mesh, center: V, unit: f32, profile: &[(f32, f32, u32, f32)], n: usize) {
    for pair in profile.windows(2) {
        let (h, r, _, _) = pair[0];
        let (y, s, c, mat) = pair[1];
        let first = m.base();
        for (level, radius) in [(h, r), (y, s)] {
            for i in 0..=n {
                let u = i as f32 / n as f32;
                let outward = polar(TAU * u);
                let normal = (outward * (y - h) + Y * (r - s)).unit();
                m.point(
                    center + (outward * radius + Y * level) * unit,
                    normal,
                    rgb(c),
                    mat,
                    u,
                    level,
                );
            }
        }
        m.grid(first, n, 1);
    }
}

pub(super) fn plinth(m: &mut Mesh) {
    let origin = v(0., 0., -0.12);
    turned(
        m,
        origin,
        1.,
        &[
            (-3.631, 3.31, INK, MATTE),
            (-3.535, 3.52, 0x64202a, GOLD),
            (-3.493, 3.565, BRASS, GOLD),
            (-3.455, 3.57, GOLDEN, GOLD),
            (-3.421, 3.53, 0x9b3e11, GOLD),
            (-3.379, 3.38, LACQUER, GOLD),
            (-3.337, 3.32, 0x56101a, GOLD),
            (-3.317, 3.33, GOLDEN, GOLD),
            (-3.09, 3.33, 0x800713, GOLD),
            (-3.063, 3.37, BRASS, GOLD),
            (-3.015, 3.52, 0x5d0c15, GOLD),
            (-2.979, 3.58, 0xb60719, GOLD),
            (-2.924, 3.61, LACQUER, GOLD),
            (-2.891, 3.61, GOLDEN, GOLD),
            (-2.865, 3.574, 0xffcd72, GOLD),
            (-2.863, 3.46, LACQUER, GOLD),
            (-2.86, 3.4, BRASS, GOLD),
            (-2.877, 3.38, 0xc84e11, GOLD),
            (-2.878, 0., 0x11343b, MATTE),
        ],
        128,
    );
    // Soft contact patches around each foot and the crest of the waves.
    for (x, z, w, d) in [
        (-2.465, 0.88, 0.99, 0.97),
        (2.452, 1.11, 0.88, 0.86),
        (0., 1.11, 2.54, 1.51),
    ] {
        m.panel(v(x, -2.867, z), X * w, Z * d, rgb(0x010509), 15.);
    }
    for side in [-1., 1.] {
        for i in 0..3 {
            let radius = 2.12 + i as f32 * 0.28;
            tube(m, 42, 5, 0.014, 0.007, rgb(0xe89536), GOLD, |u| {
                let a = 0.251 + u * 0.78;
                v(
                    (radius * a.cos() - 0.14) * side,
                    -2.862,
                    radius * a.sin() + 0.25,
                )
            });
        }
    }
    // Inlaid fret border. Each step crosses the seam of the previous repeat.
    let key = [
        (0, -1),
        (0, 1),
        (4, 1),
        (4, 0),
        (2, 0),
        (2, -1),
        (6, -1),
        (6, 1),
    ];
    for i in -1..=30 {
        for s in key.windows(2) {
            let at = |(a, b): (i32, i32)| {
                origin
                    + polar((i as f32 + a as f32 / 6.) * PI / 30.) * 3.345
                    + Y * (-3.204 + 0.073 * b as f32)
            };
            m.rod(at(s[0]), at(s[1]), 0.014, rgb(0xf8a540), GOLD);
        }
    }
    for i in 0..=56 {
        let a = i as f32 / 56. * PI;
        m.ball(
            origin + polar(a) * 3.603 - Y * 2.956,
            0.019,
            rgb(0xffb43e),
            LAMP,
            6,
        );
    }
    for side in [-1., 1.] {
        let p = v(2.74 * side, -2.87, -0.62);
        turned(
            m,
            p,
            1.,
            &[
                (0., 0.34, LACQUER, GOLD),
                (0.05, 0.34, GOLDEN, GOLD),
                (0.104, 0.26, BRASS, GOLD),
                (0.21, 0.195, LACQUER, GOLD),
                (0.24, 0.23, GOLDEN, GOLD),
                (0.25, 0., BRASS, GOLD),
            ],
            24,
        );
        for i in 0..=2 {
            let p = v(0., -2.87, 0.02);
            let r = 1.05 - i as f32 * 0.146;
            tube(m, 46, 6, 0.013, 0.009, rgb(0xf7b749), GOLD, |u| {
                p + v(
                    side * (r * 1.4 + 0.79 * (u * TAU).cos()),
                    0.014,
                    0.41 * r * (u * TAU).sin(),
                )
            });
        }
    }
}

pub(super) fn gate(m: &mut Mesh) {
    let center = v(0., 0.13, -0.62);
    let edge = |u: f32| face((u - 0.5) * 4.91 + PI * 0.5);
    for (r, z, h, c, mat) in [
        (4.08, 0., 0.136, LACQUER, GOLD),
        (4.214, 0., 0.039, GOLDEN, GOLD),
        (4.146, 0.11, 0.009, IVORY, LAMP),
        (4.00, 0.11, 0.032, GOLDEN, GOLD),
        (3.935, 0.04, 0.026, BRASS, GOLD),
        (3.855, 0.04, 0.018, GOLDEN, GOLD),
    ] {
        tube(m, 192, 10, h, h, rgb(c), mat, |t| {
            center + edge(t) * r + Z * z
        });
    }
    for i in 0..=86 {
        let t = i as f32 / 86.;
        let radial = edge(t);
        let p = center + radial * 4.076 + Z * 0.14;
        let axis = v(radial.y, -radial.x, 0.);
        let jewel = if i % 12 == 7 { JADE } else { 0xf96723 };
        if i % 6 == 1 {
            m.ball(p, 0.098, rgb(GOLDEN), GOLD, 12);
            m.ball(p + Z * 0.056, 0.075, rgb(jewel), GLASS, 12);
            for sign in [-1., 1.] {
                m.ball(p + axis * (0.135 * sign), 0.029, rgb(GOLDEN), GOLD, 8);
            }
        } else {
            for k in 0..=1 {
                let a = p + axis * (0.078 * (k as f32 * 2. - 1.));
                for sign in [-1., 1.] {
                    m.rod(a, p + radial * (0.048 * sign), 0.009, rgb(0xffaf45), GOLD);
                }
            }
        }
    }
}

fn tassel(m: &mut Mesh, p: V, r: f32, length: f32, phase: f32) {
    m.anim(7, phase);
    let q = p - Y * (r * 0.35);
    m.rod(p, q, 0.044 * r, rgb(GOLDEN), GOLD);
    m.ball(q, 0.145 * r, rgb(GOLDEN), GOLD, 14);
    m.ball(q - Y * (0.18 * r), 0.14 * r, rgb(JADE), GLASS, 13);
    m.anim(8, phase);
    let k = q - Y * (0.38 * r);
    m.frustum(
        k + Y * (0.138 * r),
        k,
        0.106 * r,
        0.157 * r,
        rgb(GOLDEN),
        GOLD,
        16,
    );
    for j in 0..22 {
        let d = polar(j as f32 * TAU / 22.);
        let end = m.rand(0.88, 1.06) * length;
        let c = if j % 4 == 1 {
            GOLDEN
        } else if j % 3 == 0 {
            RUBY
        } else {
            0xfd3b11
        };
        m.frustum(
            k + d * (0.08 * r),
            k - Y * end + d * (0.186 * r),
            0.022 * r,
            0.033 * r,
            rgb(c),
            GOLD,
            5,
        );
    }
    m.anim(0, 0.);
}

pub(super) fn knot(m: &mut Mesh, p: V, r: f32) {
    // Alternating over and under crossings run into four rounded loops.
    let top = v(p.x, 4.07, p.z - 0.24);
    m.rod(top, p + Y * r, 0.021, rgb(GOLDEN), GOLD);
    tassel(m, p - Y * r, r * 0.74, r * 0.62, 0.17);
    let axis = face(PI / 4.);
    let other = face(PI * 0.75);
    for j in 0..4 {
        let a = TAU * j as f32 / 4.;
        let along = face(a + PI / 4.);
        let across = face(a - PI / 4.);
        for i in 0..3 {
            let d = 0.43 - 0.135 * i as f32;
            tube(m, 32, 7, 0.06 * r, 0.06 * r, rgb(RUBY), GOLD, |u| {
                let a = u * PI;
                p + (along * (0.47 + (0.26 + d) * a.sin())
                    + across * (d * a.cos())
                    + Z * (0.02 * (a * 3.).cos()))
                    * r
            });
        }
        let ex = p + face(a) * (0.89 * r);
        m.ball(ex, 0.072 * r, rgb(GOLDEN), GOLD, 10);
        tube(m, 24, 6, 0.04 * r, 0.04 * r, rgb(0xff9221), GOLD, |u| {
            let a = u * TAU;
            ex + face(a).scale(v(0.18, 0.18, 0.)) * r
        });
    }
    for (dir, across, k) in [(axis, other, 1.), (other, axis, -1.)] {
        for j in 0..6 {
            let offset = (j as f32 - 2.5) * 0.16;
            let strand = |u: f32| {
                let a = (u - 0.5) * 6.;
                p + (across * offset
                    + dir * (a * 0.16)
                    + Z * ((a * PI).sin() * 0.051 * k * if j % 2 == 0 { 1. } else { -1. }))
                    * r
            };
            tube(m, 36, 6, 0.067 * r, 0.067 * r, rgb(0xed0b12), GOLD, strand);
            tube(m, 36, 4, 0.012 * r, 0.012 * r, rgb(GOLDEN), GOLD, |u| {
                strand(u) + Z * (0.065 * r)
            });
        }
    }
    m.ball(p + Z * (0.11 * r), 0.195 * r, rgb(GOLDEN), GOLD, 18);
    m.ball(p + Z * (0.234 * r), 0.121 * r, rgb(JADE), GLASS, 16);
}

// A silk lantern has a rigid inner frame with raised wire, paired caps,
// paper cutouts and a tassel that lags the wind on the frame.
pub(super) fn palace(m: &mut Mesh, p: V, hook: V, r: f32) {
    let phase = p.x * 0.17;
    let top = p + Y * (1.11 * r);
    m.rod(hook, top, 0.013, rgb(BRASS), GOLD);
    m.anim(7, phase);
    m.ball(top + Y * (r * 0.09), r * 0.123, rgb(GOLDEN), GOLD, 10);
    m.orb(p, v(1., 0.96, 1.) * r, rgb(0xfc2312), PAPER, 36);
    for side in [-1., 1.] {
        let b = p + Y * (side * 0.79 * r);
        turned(
            m,
            b,
            r,
            &[
                (-0.097 * side, 0.60, BRASS, GOLD),
                (0., 0.61, GOLDEN, GOLD),
                (0.041 * side, 0.56, IVORY, LAMP),
                (0.14 * side, 0.54, LACQUER, GOLD),
                (0.18 * side, 0.59, GOLDEN, GOLD),
                (0.19 * side, 0.38, BRASS, GOLD),
                (0.26 * side, 0.26, LACQUER, GOLD),
                (0.29 * side, 0.10, GOLDEN, GOLD),
                (0.30 * side, 0., GOLDEN, GOLD),
            ],
            28,
        );
    }
    for i in 0..=8 {
        let a = i as f32 * TAU / 16.;
        tube(m, 16, 5, 0.016 * r, 0.016 * r, rgb(GOLDEN), GOLD, |u| {
            let b = (u - 0.5) * 1.96;
            p + (polar(a) * (1.012 * b.cos()) + Y * (0.971 * b.sin())) * r
        });
        for sign in [-1., 1.] {
            tube(m, 12, 5, 0.018 * r, 0.018 * r, rgb(GOLDEN), GOLD, |u| {
                let b = sign * (0.72 - 0.17 * (u * PI).sin());
                p + (polar(a + u * PI / 8.) * (1.017 * b.cos()) + Y * (0.973 * b.sin())) * r
            });
        }
    }
    m.light(p + Z * r, 2.62 * r, rgb(0xff4310) * 0.36);
    tassel(m, p - Y * (1.08 * r), r, 1.11 * r, phase);
}

pub(super) fn gourd(m: &mut Mesh, base: V, r: f32, copper: bool) {
    let p = base + Y * r;
    let waist = p + Y * (r * 0.923);
    turned(
        m,
        base,
        r,
        &[
            (0., 0.62, INK, MATTE),
            (0.09, 0.72, BRASS, GOLD),
            (0.18, 0.69, GOLDEN, GOLD),
            (0.218, 0.52, LACQUER, GOLD),
        ],
        32,
    );
    // Two joined lobes, the copper skin broken by red silk and chased gold.
    let (color, mat) = if copper {
        (0xffa523, GOLD)
    } else {
        (0xdc1016, SILK)
    };
    m.orb(p, v(1., 0.991, 1.) * r, rgb(color), mat, 48);
    m.orb(
        p + Y * (1.405 * r),
        v(0.623, 0.64, 0.623) * r,
        rgb(color),
        GOLD,
        40,
    );
    turned(
        m,
        waist,
        r,
        &[
            (-0.13, 0.581, LACQUER, GOLD),
            (-0.081, 0.585, GOLDEN, GOLD),
            (-0.051, 0.51, BRASS, GOLD),
            (-0.027, 0.517, GOLDEN, GOLD),
            (0.016, 0.47, RUBY, GOLD),
            (0.055, 0.494, RUBY, GOLD),
            (0.087, 0.522, GOLDEN, GOLD),
            (0.126, 0.517, BRASS, GOLD),
        ],
        32,
    );
    let crown = p + Y * (1.981 * r);
    m.ball(crown, 0.257 * r, rgb(GOLDEN), GOLD, 19);
    let stem = |u: f32| {
        let a = u * 7.7;
        crown + (v(0.41, 0.381, 0.) + face(a - PI * 0.87) * (0.472 - 0.435 * u)) * r
    };
    tube(m, 34, 8, r * 0.101, r * 0.026, rgb(BRASS), GOLD, stem);
    tube(m, 34, 6, r * 0.031, r * 0.009, rgb(GOLDEN), GOLD, |u| {
        stem(u) + Z * ((0.078 - 0.061 * u) * r)
    });
    for j in 0..=8 {
        let a = j as f32 * TAU / 16.;
        for (center, scale) in [(p, r), (p + Y * (1.405 * r), r * 0.623)] {
            tube(
                m,
                24,
                6,
                0.011 * r,
                0.011 * r,
                rgb(if copper { 0xffc45b } else { GOLDEN }),
                GOLD,
                |u| {
                    let b = (u - 0.5) * 2.315;
                    center + (polar(a) * (1.0 * b.cos()) + Y * b.sin()) * scale
                },
            );
        }
        for s in [-1., 1.] {
            tube(
                m,
                16,
                6,
                0.019 * r,
                0.019 * r,
                rgb(if copper { 0xa0410d } else { GOLDEN }),
                GOLD,
                |u| {
                    let b = s * (0.842 - 0.29 * (PI * u).sin());
                    p + (polar(a + PI * u / 8.) * (1.013 * b.cos()) + Y * b.sin()) * r
                },
            );
        }
    }
    let bow = waist + Z * (r * 0.53);
    for sign in [-1., 1.] {
        tube(m, 36, 8, 0.098 * r, 0.082 * r, rgb(RUBY), GOLD, |t| {
            bow + cubic(
                v(0., 0., 0.),
                v(sign * 0.93, 0.876, 0.),
                v(sign * 1.05, -0.444, 0.14),
                v(0., 0., 0.06),
                t,
            ) * r
        });
        tube(m, 30, 7, 0.088 * r, 0.054 * r, rgb(RUBY), GOLD, |t| {
            bow + cubic(
                v(0., 0., 0.),
                v(sign * 0.61, -0.187, 0.18),
                v(sign * 0.47, -0.46, 0.50),
                v(sign * 0.91, -0.828, 0.37),
                t,
            ) * r
        });
    }
    m.ball(bow + Z * (0.14 * r), 0.164 * r, rgb(GOLDEN), GOLD, 14);
    m.ball(bow + Z * (0.24 * r), 0.102 * r, rgb(JADE), GLASS, 14);
    let badge = p + Z * (r * 0.98);
    m.orb(badge, v(0.40, 0.401, 0.057) * r, rgb(LACQUER), GOLD, 25);
    m.ring(
        badge + Z * (0.025 * r),
        X * (0.39 * r),
        Y * (0.39 * r),
        0.027 * r,
        rgb(GOLDEN),
        GOLD,
        28,
    );
    for i in 0..5 {
        let a = i as f32 * TAU / 5. + PI * 0.5;
        m.ball(
            badge + (face(a) * 0.158 + Z * 0.046) * r,
            0.113 * r,
            rgb(GOLDEN),
            GOLD,
            12,
        );
    }
    m.ball(badge + Z * (0.135 * r), 0.088 * r, rgb(0xe52b0d), GOLD, 11);
}

fn wave(m: &mut Mesh, anchor: V, r: f32, side: f32, shade: u32) {
    let crest = |t: f32| {
        let p = if t < 0.45 {
            cubic(
                v(-1.35, 0., 0.),
                v(-0.31, 0., 0.),
                v(-0.49, 1.04, 0.),
                v(0.26, 1.04, 0.),
                t / 0.45,
            )
        } else {
            let u = (t - 0.45) / 0.55;
            let a = PI * 0.5 - u * 8.14;
            v(
                0.26 + 0.33 * a.cos() * (1. - u),
                0.779 + 0.261 * a.sin() * (1. - u),
                0.,
            )
        };
        anchor + p.scale(v(side * r, r, r))
    };
    let shell = |t: f32, a: f32| {
        let width = (1. - t).powf(1.89);
        let tangent = (crest(t + 0.0005) - crest(t - 0.0005)).unit();
        let normal = Z.cross(tangent) * side * a.cos() + Z * a.sin();
        (
            crest(t) + normal * ((width * 0.47 + 0.013) * (t * 5.25).clamp(0., 1.) * r),
            normal,
        )
    };
    let first = m.base();
    for j in 0..=58 {
        let t = j as f32 / 58.;
        for i in 0..=14 {
            let u = i as f32 / 14.;
            let (p, n) = shell(t, TAU * u);
            let tint = rgb(shade).mix(rgb(0x61cfba), t * 0.53) * (0.83 + 0.23 * n.y);
            let mut point = p;
            point.y = point.y.max(anchor.y);
            m.point(point, n, tint, GOLD, u, t);
        }
    }
    m.grid(first, 14, 58);
    for a in [0.31, 0.92, 1.49, 2.16] {
        tube(m, 55, 5, r * 0.022, r * 0.008, rgb(GOLDEN), GOLD, |u| {
            let (mut p, n) = shell(u, a);
            p.y = p.y.max(anchor.y);
            p + n * (0.009 * r)
        });
    }
    for j in 0..5 {
        let u = j as f32 / 5.;
        let p = anchor + v(side * (0.57 + u * 0.39), 1.14 - 0.47 * u * u, 0.) * r;
        let h = (0.052 - 0.029 * u) * r;
        m.ball(p, h, rgb(if j % 2 == 1 { IVORY } else { GOLDEN }), GOLD, 10);
    }
}

pub(super) fn current(m: &mut Mesh) {
    wave(m, v(-0.71, -2.855, 0.76), 0.865, -1., 0x0e6a68);
    wave(m, v(1.18, -2.855, 0.72), 0.917, 1., 0x0c5c66);
    wave(m, v(0.08, -2.855, 1.12), 0.77, 1., 0x068088);
    wave(m, v(-0.69, -2.855, 1.53), 0.48, -1., 0x056666);
}
