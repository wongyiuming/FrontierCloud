//! A swept, articulated lantern. Local x runs from the mouth to the tail.
//! Every wire, pearl and silk panel is skinned in the same coordinate system.
use super::*;

pub(crate) fn spine(t: f32) -> [V; 25] {
    std::array::from_fn(|i| {
        let x = i as f32 / 3.;
        let s = x / 8.;
        let swing = t * 17. - s * 6.;
        v(
            -3.05 + 0.806 * x + 0.13 * (t * 3.).sin(),
            0.32 + 0.96 * (x * 0.676).cos()
                + 0.13 * (t * 7.).sin()
                + (0.045 + 0.16 * s * s) * swing.sin(),
            1.14 + 0.54 * (0.73 * x + 0.93).cos()
                + 0.22 * (t * 5. + s * 3.).sin()
                + (0.09 + 0.49 * s * s) * swing.cos(),
        )
    })
}

fn profile(x: f32) -> f32 {
    let u = (x / 5.25).clamp(0., 1.);
    0.14 + 2.89 * u.powf(0.536) * (1. - u).powf(1.28)
}

fn hull(x: f32, a: f32, h: f32) -> V {
    let r = profile(x) + h;
    v(x, a.sin() * r, a.cos() * r * 0.79)
}

fn normal(x: f32, a: f32) -> V {
    v(
        (profile(x - 0.002) - profile(x + 0.002)) * 250.,
        a.sin(),
        a.cos() / 0.79,
    )
    .unit()
}

fn head(m: &mut Mesh) {
    let start = m.base();
    for j in 0..=72 {
        let u = j as f32 / 72.;
        let x = u.powf(1.48) * 5.24;
        for i in 0..=64 {
            let a = i as f32 / 64. * TAU;
            let belly = ((-a.sin() - 0.12) * 1.56).clamp(0., 1.);
            let c = rgb(0xf33211)
                .mix(rgb(0xb20618), (0.45 + 0.53 * a.sin()).clamp(0., 1.))
                .mix(rgb(0xffbe69), belly);
            let c = c.mix(rgb(0x790616), ((x - 1.21) * 6.).clamp(0., 1.) * 0.76);
            m.point(hull(x, a, 0.), normal(x, a), c, GOLD, u, a / TAU);
        }
    }
    m.grid(start, 64, 72);
    // Hollow lips, domed iris and inset enamel pupils.
    m.orb(
        v(-0.029, 0., 0.),
        v(0.045, 0.115, 0.123),
        rgb(0x550611),
        MATTE,
        24,
    );
    m.ring(
        v(0., 0., 0.),
        Y * 0.132,
        Z * 0.143,
        0.049,
        rgb(0xff7729),
        GOLD,
        32,
    );
    m.ring(
        v(-0.028, 0., 0.),
        Y * 0.121,
        Z * 0.126,
        0.014,
        rgb(GOLDEN),
        GOLD,
        32,
    );
    for side in [-1., 1.] {
        let eye = hull(0.67, 0.166, 0.018).scale(v(1., 1., side));
        for (z, r, h, col, mat) in [
            (-0.036, 0.298, 0.128, 0x9b0c0c, GOLD),
            (0.018, 0.262, 0.114, 0xffbb42, GOLD),
            (0.071, 0.225, 0.081, 0xffcf64, LAMP),
            (0.101, 0.20, 0.079, 0x2b100e, GOLD),
            (0.134, 0.168, 0.064, 0x0b0712, MATTE),
        ] {
            m.orb(
                eye + Z * (side * z) - X * z * 0.42,
                v(r, r, h),
                rgb(col),
                mat,
                28,
            );
        }
        for (x, y, z, r) in [(-0.109, 0.071, 0.19, 0.050), (-0.018, -0.069, 0.20, 0.021)] {
            m.ball(eye + v(x, y, side * z), r, rgb(IVORY), LAMP, 10);
        }
        let cheek = |x: f32, a: f32, h: f32| hull(x, a, h).scale(v(1., 1., side));
        for (off, h, r, c) in [
            (0., 0.017, 0.065, 0x79080a),
            (-0.03, 0.069, 0.034, GOLDEN),
            (-0.144, 0.021, 0.014, 0xffcf6e),
        ] {
            tube(m, 46, 7, r, r, rgb(c), GOLD, |u| {
                let a = PI * (u - 0.5);
                cheek(1.14 + 0.31 * a.cos() + off, a, h)
            });
        }
        // The outer whisker traces a second, much smaller curve inside the cheek.
        tube(m, 32, 8, 0.043, 0.008, rgb(GOLDEN), GOLD, |t| {
            cubic(
                v(0., -0.05, 0.105 * side),
                v(-0.946, -0.651, 0.657 * side),
                v(0.14, -1.72, 0.826 * side),
                v(0.412, -1.148, 0.793 * side),
                t,
            )
        });
        tube(m, 34, 7, 0.025, 0.006, rgb(0xffb440), GOLD, |t| {
            cubic(
                v(0.01, -0.08, 0.114 * side),
                v(0.01, -0.59, 0.73 * side),
                v(0.63, -1.19, 1.11 * side),
                v(1.27, -0.34, 0.91 * side),
                t,
            )
        });
        // Scroll work follows the changing section of the head.
        for (k, r) in [(0., 0.04), (0.10, 0.019)] {
            tube(m, 36, 7, r, 0.003, rgb(GOLDEN), GOLD, |t| {
                let a = PI * t;
                cheek(0.27 + t * 0.87, 0.39 + (a + 0.25).sin() * 0.21 + k, 0.018)
            });
        }
        tube(m, 42, 6, 0.028, 0.009, rgb(0xffd681), GOLD, |t| {
            let a = t * 7.6;
            let x = 1.033 + (0.41 - 0.357 * t) * a.sin();
            let y = -0.225 - (0.216 - 0.202 * t) * a.cos();
            cheek(x, y, 0.014)
        });
        for (x, a, r) in [
            (0.18, 0.23, 0.038),
            (0.22, 0.34, 0.019),
            (0.38, -0.19, 0.033),
            (0.452, -0.245, 0.021),
            (0.978, 0.166, 0.046),
            (1.095, 0.227, 0.027),
            (1.1, 0.061, 0.02),
        ] {
            m.ball(cheek(x, a, 0.023), r, rgb(0xffd892), GOLD, 9);
        }
    }
}

// A scale is a bent, cambered panel. Its gilded welt sits above the next
// course and has matching normals all around the shingled edge.
fn scales(m: &mut Mesh) {
    let mut x = 1.384;
    for j in 0..17 {
        let spacing = 0.28 - 0.0069 * j as f32;
        let n = if j >= 14 {
            10
        } else if j >= 11 {
            14
        } else {
            18
        };
        let half = PI / n as f32;
        for i in 0..n {
            let a = (i as f32 + 0.5 * (j % 2) as f32) * 2. * half;
            let c = rgb(0xf13212)
                .mix(rgb(0xb1121a), (a.sin() * 0.8 + 0.25).clamp(0., 1.))
                .mix(rgb(0xffbd5a), (-a.sin() * 1.28 - 0.23).clamp(0., 1.))
                .mix(rgb(0xff911a), m.rand(0., 0.31));
            let scale = |u: f32, t: f32| {
                let b = (u - 0.5) * PI;
                let a = a + b.sin() * half * 1.035;
                let x = x + spacing * (t * (0.68 + 0.80 * b.cos()) - 0.58)
                    - (1. - a.cos().abs()) * 0.21;
                let h = 0.012 + 0.051 * t + 0.044 * b.cos() * (PI * t).sin();
                (hull(x, a, h), normal(x, a))
            };
            let start = m.base();
            for j in 0..=5 {
                let t = j as f32 / 5.;
                for k in 0..=10 {
                    let u = k as f32 / 10.;
                    let (p, n) = scale(u, t);
                    let tangent = (scale(u + 0.002, t).0 - scale(u - 0.002, t).0).unit();
                    let n = (n + tangent * (u * 0.43 - 0.215) + X * (0.37 * t - 0.22)).unit();
                    m.point(p, n, c * (0.72 + t * 0.34), SCALE, u, t);
                }
            }
            m.grid(start, 10, 5);
            tube(m, 10, 5, 0.015, 0.015, rgb(GOLDEN), GOLD, |u| {
                scale(u, 1.).0
            });
        }
        x += spacing;
    }
}

type Ray = [V; 4];
fn fin(m: &mut Mesh, rays: [Ray; 3], base: u32, edge: u32, flutter: f32) {
    // The three cubic guides let the membrane flare at its root and
    // narrow to a tip. Subtle pleats continue through the rolled hem.
    let surface = |u: f32, t: f32| {
        let [a, b, c] = rays.map(|[a, b, c, d]| cubic(a, b, c, d, t));
        let fold = (TAU * 12. * u).cos();
        a.mix(b, u).mix(b.mix(c, u), u)
            + Z * (0.036 * fold * t + 0.133 * t * (u * 4. + t * 4.).sin())
            + Y * (0.025 * fold * t * t)
    };
    let first = m.base();
    for j in 0..=24 {
        let t = j as f32 / 24.;
        m.anim(5, t * flutter);
        for i in 0..=60 {
            let u = i as f32 / 60.;
            let p = surface(u, t);
            let n = (surface(u + 0.001, t) - surface(u - 0.001, t))
                .cross(surface(u, t + 0.001) - surface(u, t - 0.001))
                .unit();
            let c = rgb(base).mix(rgb(edge), t.powf(1.4));
            m.point(p, n, c * (0.71 + 0.39 * (PI * t).sin()), FIN, u, t);
        }
    }
    m.grid(first, 60, 24);
    for i in 0..=12 {
        let u = i as f32 / 12.;
        let r = if i % 12 == 0 { 0.024 } else { 0.008 };
        // Keep the same per-vertex travel on cords and cloth.
        for j in 0..24 {
            let t = j as f32 / 24.;
            m.anim(5, (t + 0.021) * flutter);
            let c = rgb(if i % 12 == 0 { GOLDEN } else { 0xffae42 });
            m.rod(surface(u, t), surface(u, t + 1. / 24.), r, c, GOLD);
        }
    }
    m.anim(5, flutter);
    tube(m, 60, 6, 0.017, 0.017, rgb(0xffdf88), GOLD, |u| {
        surface(u, 1.)
    });
    m.anim(5, 0.);
}

pub(super) fn lantern(m: &mut Mesh) {
    m.anim(5, 0.);
    head(m);
    scales(m);
    fin(
        m,
        [
            [
                v(4.76, 0.06, 0.),
                v(5.71, 0.55, 0.),
                v(5.56, 1.74, 0.03),
                v(7.58, 1.62, 0.25),
            ],
            [
                v(4.86, 0., 0.),
                v(5.91, 0.27, 0.),
                v(6.35, 0.91, 0.33),
                v(6.11, 0.79, 0.34),
            ],
            [
                v(4.98, -0.13, 0.),
                v(5.88, -0.14, 0.),
                v(6.28, 0.26, 0.02),
                v(6.87, -0.08, 0.1),
            ],
        ],
        0x820318,
        0xf73a0d,
        1.,
    );
    fin(
        m,
        [
            [
                v(4.81, -0.02, 0.),
                v(5.94, 0.13, -0.15),
                v(6.54, -0.37, 0.08),
                v(6.93, -0.18, 0.1),
            ],
            [
                v(4.79, -0.04, 0.),
                v(5.93, -0.21, -0.04),
                v(6.58, -0.92, 0.13),
                v(6.54, -0.39, 0.02),
            ],
            [
                v(4.74, -0.19, 0.),
                v(5.69, -0.94, 0.),
                v(5.96, -1.48, 0.23),
                v(7.1, -1.39, 0.26),
            ],
        ],
        0x900311,
        0xf8501a,
        -1.,
    );
    fin(
        m,
        [
            [
                v(1.28, 0.88, 0.),
                v(1.52, 1.03, 0.),
                v(1.73, 2.18, -0.29),
                v(2.95, 1.97, -0.26),
            ],
            [
                v(2.39, 0.71, 0.),
                v(2.42, 1.38, 0.),
                v(3.37, 1.28, -0.09),
                v(3.36, 0.91, -0.11),
            ],
            [
                v(3.74, 0.37, 0.),
                v(4.24, 0.78, 0.),
                v(4.67, 0.49, 0.01),
                v(5.01, 0.73, 0.03),
            ],
        ],
        0xab041c,
        0xf66422,
        0.8,
    );
    for side in [-1., 1.] {
        let z = side * 0.827;
        fin(
            m,
            [
                [
                    v(1.3, -0.12, z),
                    v(1.6, -0.87, z * 1.53),
                    v(1.82, -1.62, z * 1.22),
                    v(3.33, -1.31, z * 1.62),
                ],
                [
                    v(1.52, -0.08, z),
                    v(2.22, -0.49, z * 1.48),
                    v(2.67, -0.99, z * 1.14),
                    v(2.60, -0.64, z * 1.4),
                ],
                [
                    v(1.74, 0.01, z),
                    v(2.32, 0.27, z * 1.31),
                    v(2.77, -0.19, z * 1.44),
                    v(2.76, -0.08, z * 1.33),
                ],
            ],
            0x8d0317,
            0xfb6220,
            side,
        );
        fin(
            m,
            [
                [
                    v(3.05, -0.6, z * 0.24),
                    v(3.42, -1.13, z * 0.37),
                    v(3.91, -1.14, z * 0.57),
                    v(4.84, -0.847, z * 0.71),
                ],
                [
                    v(3.41, -0.47, z * 0.33),
                    v(3.71, -0.74, z * 0.43),
                    v(4.31, -0.96, z * 0.68),
                    v(4.58, -0.66, z * 0.83),
                ],
                [
                    v(3.62, -0.35, z * 0.4),
                    v(3.98, -0.29, z * 0.69),
                    v(4.25, -0.67, z * 0.88),
                    v(4.45, -0.47, z * 0.73),
                ],
            ],
            0x03595b,
            0x2eb9ad,
            side,
        );
    }
    m.anim(0, 0.);
}
