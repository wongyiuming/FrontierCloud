//! Windblown rider. The moving limbs are authored in the crank's rest pose.
use crate::mesh::*;

const PLUME: u32 = 0xfff9e9;
const INK: u32 = 0x132741;
const POPPY: u32 = 0xeb3436;

// Closed cross sections with normals from the actual curved surface. The
// longitudinal coordinate doubles as the wind weight on both scarf tails.
fn sweep(
    m: &mut Mesh,
    rows: usize,
    material: f32,
    shape: impl Fn(f32, f32) -> V,
    tint: impl Fn(f32, f32) -> V,
) {
    let start = m.base();
    let cols = 32;
    for j in 0..=rows {
        let t = j as f32 / rows as f32;
        if m.motion == 3. {
            m.anim(3, t);
        }
        for i in 0..=cols {
            let u = i as f32 / cols as f32;
            let a = u * TAU;
            let r = t.clamp(0.002, 0.998);
            let tangent = shape(r + 0.001, a) - shape(r - 0.001, a);
            let side = shape(r, a + 0.01) - shape(r, a - 0.01);
            let n = side.cross(tangent).unit();
            m.point(shape(t, a), n, tint(t, a), material, u, t);
        }
    }
    m.grid(start, cols, rows);
}

// A rounded quill, fuller at its root and flattened along its depth.
fn plume(m: &mut Mesh, root: V, tip: V, width: f32, depth: f32, color: u32) {
    let up = Z.cross(tip - root).unit();
    let outward = (tip - root).unit().cross(up);
    sweep(
        m,
        16,
        MATTE,
        |t, a| {
            let radius = (4. * t * (1. - t)).sqrt() * (1.19 - 0.44 * t);
            root.mix(tip, t) + (up * (a.cos() * width) + outward * (a.sin() * depth)) * radius
        },
        |t, _| rgb(color) * (0.92 + t * 0.1),
    );
}

fn plumage(m: &mut Mesh) {
    m.anim(12, 0.);
    for i in 0..5 {
        let spread = (i as f32 - 2.) / 2.;
        plume(
            m,
            v(-1., 0.7, 0.),
            v(
                -2.45 + spread.abs() * 0.26,
                1.16 + spread * 0.24,
                spread * 0.32,
            ),
            0.18,
            0.11,
            0x506681,
        );
    }
    // Pear-shaped torso tapers into the neck.
    sweep(
        m,
        44,
        MATTE,
        |t, a| {
            let belly = (4. * t * (1. - t)).sqrt() * (1.53 - 1.04 * t - 0.14 * (PI * t * t).sin());
            let center = v(
                -0.73 + 0.94 * t * t - 0.09 * (TAU * t).sin(),
                -0.044 + 2.62 * t,
                0.,
            );
            center + v(-belly * a.cos(), 0., 0.78 * belly * a.sin())
        },
        |t, a| rgb(0xb8cadd).mix(rgb(PLUME), (0.26 + t - 0.45 * a.cos()).clamp(0., 1.)),
    );
    m.anim(13, 0.);
    for side in [-1., 1.] {
        let shoulder = v(-1.25, 1.18, 0.51 * side);
        let wrist = v(0.98, 0.58, 0.59 * side);
        plume(m, shoulder, wrist, 0.35, 0.28, 0x647f98);
        // The longest primary feathers hook over the grips.
        for i in 0..4 {
            let s = i as f32 / 3.;
            plume(
                m,
                v(0.04, 0.72 + s * 0.24, 0.69 * side),
                v(1.015 + s * 0.24, 0.32 + 0.18 * s, (0.61 - 0.16 * s) * side),
                0.112,
                0.115,
                [0x344762, 0x405974, 0x59758e, 0x728da3][i],
            );
        }
        // Curl the leading edge of the wing around the leather handle.
        for i in 0..3 {
            let z = (0.46 + 0.082 * i as f32) * side;
            let base = v(1.12, 0.52, z);
            let tip = v(1.21, 0.405, z);
            let shade = [0x3c5575, 0x334763, 0x283c5a][i];
            plume(m, base - X * 0.18, tip, 0.079, 0.055, shade);
            plume(
                m,
                tip + Y * 0.05,
                tip - Y * 0.11 - X * 0.067,
                0.04,
                0.044,
                shade,
            );
        }
        for i in 0..5 {
            let s = i as f32 / 4.;
            plume(
                m,
                v(-1.06, 1.06 + s * 0.13, 0.68 * side),
                v(0.22 + 0.63 * s, 0.39 + 0.46 * s, (0.73 - 0.09 * s) * side),
                0.15,
                0.165,
                [0xa7bfd2, 0xc1d4e0, 0xd3e2e9, 0xe3ecef, 0xf7f5eb][i],
            );
        }
        plume(
            m,
            v(-1.25, 1.23, 0.6 * side),
            v(0.11, 0.94, 0.84 * side),
            0.34,
            0.24,
            0xf7f7ef,
        );
        for i in 0..3 {
            let s = i as f32 * 0.13;
            plume(
                m,
                v(-0.83, 1.09 + s, 0.888 * side),
                v(-0.28 + s, 0.83 + s, 0.986 * side),
                0.095,
                0.052,
                PLUME,
            );
        }
    }
}

fn scarf(m: &mut Mesh) {
    m.anim(12, 0.);
    m.orb(
        v(-0.17, 1.74, 0.),
        v(0.78, 0.238, 0.664),
        rgb(0xb32338),
        SILK,
        40,
    );
    m.orb(
        v(-0.16, 1.86, 0.),
        v(0.79, 0.206, 0.659),
        rgb(POPPY),
        SILK,
        40,
    );
    m.orb(
        v(-0.83, 1.86, 0.32),
        v(0.29, 0.22, 0.25),
        rgb(POPPY),
        SILK,
        26,
    );
    for (length, lift, color) in [(1.86, 0.08, 0xb82137), (2.18, 0.58, POPPY)] {
        m.anim(3, 0.);
        sweep(
            m,
            80,
            SILK,
            |t, a| {
                let wave = (t * 8. + lift).sin();
                let width = (0.12 + 0.061 * t) * a.cos();
                v(
                    -0.84 - length * t + 0.4 * width * t,
                    1.86 + lift * t + 0.125 * wave + width,
                    0.31 - 0.28 * t + 0.15 * wave - 0.048 * a.sin() + width * wave * 0.53,
                )
            },
            |t, _| {
                if (0.812..0.85).contains(&t) || (0.888..0.925).contains(&t) {
                    rgb(0xffe5b4)
                } else {
                    rgb(color)
                }
            },
        );
    }
}

fn bill(m: &mut Mesh) {
    // A bow-shaped smile separates the soft, golden pouch from the much
    // shallower, rigid upper bill. Their end points meet under a curved hook.
    let seam = |t: f32| 2.22 - 0.41 * t - 0.13 * (PI * t).sin();
    let width = |t: f32| 0.54 * (1. - t).sqrt() * (1. + t * 0.25);
    sweep(
        m,
        58,
        MATTE,
        |t, a| {
            let depth = 0.72 * (4. * t * (1. - t)).sqrt() * (1.4 - 0.91 * t) + 0.05 * (1. - t);
            v(
                0.485 + 2.31 * t,
                seam(t) - 0.026 - depth * (1. - a.cos()) * 0.5,
                width(t) * a.sin(),
            )
        },
        |t, a| {
            rgb(0xd9512f).mix(rgb(0xffbf51), (1. + a.cos()) * 0.5)
                * (0.98 + 0.02 * (a * 13.).cos() * (t * PI).sin())
        },
    );
    sweep(
        m,
        56,
        MATTE,
        |t, a| {
            v(
                0.46 + 2.37 * t,
                seam(t) + 0.04 * a.cos() - 0.025,
                width(t) * a.sin(),
            )
        },
        |_, _| rgb(0x843322),
    );
    sweep(
        m,
        58,
        MATTE,
        |t, a| {
            let height = (0.17 - 0.075 * t) * (1. - t.powi(24)).sqrt();
            v(
                0.447 + 2.428 * t,
                seam(t) + (1. + a.cos()) * height - 0.048 * t.powi(16),
                (width(t) + 0.035) * a.sin(),
            )
        },
        |t, a| rgb(0xff8b23).mix(rgb(0xffdc74), (1. + a.cos()) * 0.5 * (1. - t)),
    );
    plume(
        m,
        v(2.759, 1.909, 0.),
        v(2.87, 1.69, 0.),
        0.07,
        0.129,
        0xf66b23,
    );
    for side in [-1., 1.] {
        m.orb(
            v(1.05, 2.237, 0.529 * side),
            v(0.077, 0.028, 0.023),
            rgb(0xa4461e),
            MATTE,
            20,
        );
    }
}

fn cap(m: &mut Mesh) {
    // Navy brim and piped French blue crown.
    m.orb(
        v(0.68, 2.935, 0.),
        v(0.784, 0.069, 0.691),
        rgb(0x16345f),
        MATTE,
        48,
    );
    m.orb(
        v(0.66, 2.98, 0.),
        v(0.786, 0.064, 0.7),
        rgb(0x336da5),
        MATTE,
        48,
    );
    sweep(
        m,
        38,
        SILK,
        |t, a| {
            let radius = (1. - t * t).sqrt() * (1. + 0.024 * (a * 6.).cos());
            v(
                0.28 - 0.173 * t - 0.797 * radius * a.cos(),
                2.841 + 0.621 * t - 0.1 * radius * a.cos(),
                0.712 * radius * a.sin(),
            )
        },
        |t, a| {
            if t < 0.13 {
                rgb(0x112e59)
            } else if t < 0.165 {
                rgb(0xffd77d)
            } else {
                rgb(0x235fa9) * (0.98 + 0.07 * (a * 6.).cos())
            }
        },
    );
    m.ball(v(0.106, 3.475, 0.), 0.075, rgb(0xffb54b), GOLD, 20);
    for side in [-1., 1.] {
        let badge = v(0.305, 3.177, 0.575 * side);
        m.orb(badge, v(0.146, 0.138, 0.069), rgb(0xffdc78), GOLD, 32);
        m.orb(
            badge + Z * (0.035 * side),
            v(0.113, 0.106, 0.052),
            rgb(0xfff3d2),
            MATTE,
            24,
        );
        for i in 0..3 {
            let angle = 2.3 + i as f32 * 0.5;
            m.frustum(
                badge + Z * (0.09 * side),
                badge + Z * (0.09 * side) + face(angle) * 0.081,
                0.012,
                0.022,
                rgb(0xe25a36),
                MATTE,
                10,
            );
        }
    }
}

fn head(m: &mut Mesh) {
    m.anim(2, 0.);
    m.orb(
        v(0.238, 2.421, 0.),
        v(0.837, 0.8, 0.756),
        rgb(PLUME),
        MATTE,
        52,
    );
    for i in 0..3 {
        let s = i as f32 * 0.096;
        plume(
            m,
            v(-0.18, 2.388 + s, 0.),
            v(-0.64 - s * 1.08, 2.316 + 2.21 * s, 0.),
            0.116,
            0.32,
            PLUME,
        );
    }
    bill(m);
    cap(m);
    for side in [-1., 1.] {
        m.anim(2, 0.);
        m.orb(
            v(0.036, 2.233, 0.702 * side),
            v(0.143, 0.069, 0.034),
            rgb(0xffb999),
            MATTE,
            24,
        );
        plume(
            m,
            v(0.187, 2.724, 0.7 * side),
            v(0.458, 2.768, 0.68 * side),
            0.041,
            0.032,
            0x374461,
        );
        m.anim(2, 1.);
        let p = v(0.405, 2.46, 0.738 * side);
        let out = Z * side;
        m.orb(p, v(0.209, 0.234, 0.077), rgb(0xffebba), MATTE, 36);
        m.orb(p + out * 0.031, v(0.181, 0.211, 0.078), rgb(INK), MATTE, 36);
        m.orb(
            p + out * 0.051 - Y * 0.014,
            v(0.157, 0.177, 0.087),
            rgb(0x3295ac),
            MATTE,
            32,
        );
        let iris = p + out * 0.085 + X * 0.018 + Y * 0.01;
        m.orb(iris, v(0.137, 0.158, 0.078), rgb(0x0c1a31), MATTE, 32);
        m.ball(
            iris + out * 0.069 - X * 0.047 + Y * 0.077,
            0.049,
            rgb(0xffffff),
            LAMP,
            20,
        );
        m.ball(
            iris + out * 0.062 + X * 0.076 - Y * 0.042,
            0.021,
            rgb(0xc0efff),
            LAMP,
            14,
        );
    }
}

fn leg(m: &mut Mesh, side: f32) {
    let hip = v(-0.58, 0.24, 0.38 * side);
    let knee = v(0.12, -0.55, hip.z);
    let heel = v(-0.34, -1.655, hip.z);
    let orange = rgb(0xff912f);
    m.anim(4, 0.);
    m.frustum(hip, knee, 0.107, 0.079, orange, MATTE, 20);
    plume(
        m,
        hip + Y * 0.23,
        hip.mix(knee, 0.67),
        0.224,
        0.169,
        0xe8eef2,
    );
    m.ball(knee, 0.097, orange, MATTE, 20);
    m.anim(5, 0.);
    m.frustum(knee, heel, 0.074, 0.067, orange, MATTE, 20);
    m.anim(6, 0.);
    m.orb(heel - Y * 0.044, v(0.145, 0.106, 0.11), orange, MATTE, 24);
    m.ball(heel, 0.078, orange, MATTE, 16);
    let root = heel - Y * 0.091;
    for i in -1..=1 {
        let tip = root + v(0.575 - 0.073 * (i as f32).abs(), -0.008, 0.205 * i as f32);
        m.frustum(root, tip, 0.058, 0.041, orange, MATTE, 16);
        m.ball(tip, 0.041, rgb(0xffad39), MATTE, 16);
        if i != 0 {
            let fold = root + v(0.45, 0.012, 0.116 * i as f32);
            m.quad(
                root,
                tip,
                fold,
                root + v(0.575, -0.008, 0.),
                rgb(0xf8731f),
                MATTE,
            );
        }
    }
}

pub fn model(m: &mut Mesh) {
    plumage(m);
    scarf(m);
    head(m);
    leg(m, -1.);
    leg(m, 1.);
    m.anim(0, 0.);
}
