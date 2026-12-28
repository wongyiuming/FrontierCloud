//! Flowering plum stems, chased metal leaves and polished winter berries.
use super::*;

fn blossom(m: &mut Mesh, p: V, r: f32, col: V, angle: f32) {
    let normal = v(0.55 * (angle * 17.).cos(), 0.48 * (angle * 12.).cos(), 1.).unit();
    let x_axis = Y.cross(normal).unit();
    let y_axis = normal.cross(x_axis);
    for j in 0..5 {
        let a = j as f32 * TAU / 5. + angle;
        let out = x_axis * a.cos() + y_axis * a.sin();
        let across = normal.cross(out);
        let start = m.base();
        for i in 0..=5 {
            let t = i as f32 / 5.;
            let h = t * t * 0.47;
            let width = (PI * t).sin().max(0.).sqrt() * (0.19 + 0.29 * t);
            for k in 0..=6 {
                let u = k as f32 / 3. - 1.;
                let q = out * (t + u * 0.036)
                    + across * (width * u)
                    + normal * (h + 0.14 * u * u - 0.062 * (t * PI).sin());
                let n = (normal - out * (0.85 * t) - across * (0.53 * u)).unit();
                m.point(p + q * r, n, col * (0.64 + 0.53 * t), GOLD, t, u);
            }
        }
        m.grid(start, 6, 5);
        let tip = p + (normal * 0.42 + out * 0.22) * r;
        m.rod(p, tip, 0.026 * r, rgb(GOLDEN), GOLD);
        m.ball(tip, 0.066 * r, rgb(IVORY), LAMP, 5);
    }
    m.ball(p + normal * (r * 0.19), r * 0.184, rgb(0xff941e), GOLD, 9);
}

fn leaf(m: &mut Mesh, p: V, q: V, col: u32) {
    let axis = q - p;
    let width = Z.cross(axis) * 0.189;
    let first = m.base();
    for i in 0..=9 {
        let t = i as f32 / 9.;
        let bulge = (t * PI).sin();
        for j in -1..=1 {
            let s = j as f32;
            let n = (Z + width.unit() * (0.65 * s) + axis.unit() * (t - 0.5)).unit();
            m.point(
                p + axis * t + (width * s + Z * (0.068 - 0.05 * s * s)) * bulge,
                n,
                rgb(col) * (0.76 + t * 0.24),
                GOLD,
                s,
                t,
            );
        }
    }
    m.grid(first, 2, 9);
}

pub(super) fn sprig(m: &mut Mesh, path: [V; 4], r: f32, count: usize) {
    let [a, b, c, d] = path;
    let branch = |t: f32| cubic(a, b, c, d, t);
    let seed = a.x * 0.15;
    m.anim(9, seed);
    tube(m, 36, 7, 0.075 * r, 0.012 * r, rgb(0x8c4317), WOOD, branch);
    tube(m, 36, 5, 0.021 * r, 0.007 * r, rgb(BRASS), GOLD, |u| {
        branch(u) + Z * ((0.052 - 0.04 * u) * r)
    });
    for j in 0..count {
        let t = (j as f32 + m.rand(0.1, 0.92)) / count as f32;
        let root = branch(t);
        let scale = (0.96 - 0.51 * t) * r;
        let side = if j % 2 == 0 { 1. } else { -1. };
        let along = (d - a).unit();
        let normal = Z.cross(along).unit();
        let wind = m.rand(-0.12, 0.17);
        let tip = root
            + (along * m.rand(0.22, 0.67) + normal * (m.rand(0.29, 0.81) * side) + Z * wind)
                * scale;
        let elbow = root.mix(tip, 0.55) + normal * (0.086 * side * r);
        m.frustum(
            root,
            elbow,
            0.027 * scale,
            0.018 * scale,
            rgb(BRASS),
            GOLD,
            6,
        );
        m.frustum(
            elbow,
            tip,
            0.018 * scale,
            0.008 * scale,
            rgb(BRASS),
            GOLD,
            6,
        );
        let dir = (along * 0.51 - normal * (0.11 * side) + Z * 0.22) * scale;
        leaf(
            m,
            elbow,
            elbow + dir,
            if j % 3 == 0 { 0xf5aa33 } else { 0xad6417 },
        );
        if j % 3 != 2 {
            let c = rgb([0xff563d, 0xcf071c, 0xff9c82, 0xfe1e24, 0xea1323][j % 5]);
            let angle = m.rand(0., TAU);
            let size = m.rand(0.168, 0.286) * scale;
            blossom(m, tip, size, c, angle);
        }
        for i in 0..3 {
            let stem = if i == 0 { root } else { elbow };
            let p = stem
                + (face(m.rand(0., TAU)) * m.rand(0.15, 0.32) + Z * (0.198 * i as f32)) * scale;
            m.rod(stem, p, 0.009 * scale, rgb(BRASS), GOLD);
            let rad = m.rand(0.056, 0.113) * scale;
            let bright = i == 0 && j % 3 == 1;
            m.ball(p, rad, rgb(if bright { GOLDEN } else { RUBY }), GOLD, 8);
            if bright {
                m.glint(p + Z * rad, rad * 2.44, rgb(IVORY) * 0.93);
            }
        }
    }
    m.anim(0, 0.);
}

pub(super) fn arrangement(m: &mut Mesh) {
    sprig(
        m,
        [
            v(-3.31, 2.52, -0.41),
            v(-2.71, 3.25, -0.11),
            v(-2.37, 2.93, -0.14),
            v(-1.28, 3.17, 0.08),
        ],
        1.12,
        11,
    );
    sprig(
        m,
        [
            v(-3.27, 2.37, -0.64),
            v(-3.48, 3.08, -0.63),
            v(-2.41, 3.52, -0.44),
            v(-2.43, 4.15, -0.53),
        ],
        0.91,
        7,
    );
    sprig(
        m,
        [
            v(2.65, -2.85, 0.26),
            v(3.86, -1.96, 0.17),
            v(3.83, -1.38, -0.16),
            v(4.67, 0.68, -0.25),
        ],
        1.08,
        15,
    );
    sprig(
        m,
        [
            v(2.8, -2.84, 0.15),
            v(3.79, -2.43, 0.42),
            v(4.11, -2.04, 0.2),
            v(4.93, -1.74, 0.09),
        ],
        0.92,
        11,
    );
    sprig(
        m,
        [
            v(-2.33, -2.75, 0.49),
            v(-3.22, -2.11, 0.43),
            v(-3.64, -1.33, 0.28),
            v(-3.34, -0.33, 0.25),
        ],
        0.914,
        11,
    );
    sprig(
        m,
        [
            v(-2.72, -2.74, 0.37),
            v(-3.42, -2.26, 0.38),
            v(-3.92, -2.14, 0.39),
            v(-4.34, -1.68, 0.35),
        ],
        0.86,
        9,
    );
}
