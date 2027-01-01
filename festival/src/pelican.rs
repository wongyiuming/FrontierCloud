use crate::mesh::*;
mod bike;
mod rider;

// A low headland beyond the sailing channel. Its meshes share the cached
// sky pass, while the closer boats and their wakes drift independently.
fn headland(m: &mut Mesh) {
    let foot = v(6.7, -0.87, -10.);
    let blue = rgb(0x2e5874);
    let red = rgb(0xd55548);
    let shell = rgb(0xffefcb);
    m.anim(0, 0.);
    let shore = foot - Y * 0.64;
    let mut prev = shore - X * 2.3;
    for i in 1..=26 {
        let t = i as f32 / 26.;
        let x = 4.6 * t - 2.3;
        let h = (t * PI).sin().max(0.) * m.rand(0.64, 0.84);
        let base = shore + X * x;
        let ridge = base + Y * h;
        let rock = rgb(0x325a71).mix(rgb(0x559390), m.rand(0.2, 0.8));
        let left = base - X * (4.6 / 26.);
        if i == 1 {
            m.tri(prev, ridge, base, rock, LAMP);
        } else if i == 26 {
            m.tri(prev, base, left, rock, LAMP);
        } else {
            m.quad(prev, ridge, base, left, rock, LAMP);
        }
        m.rod(prev, ridge, 0.041, rgb(0x61987b), LAMP);
        if x.abs() > 0.56 && h > 0.29 {
            let top = ridge + Y * m.rand(0.12, 0.53);
            let root = ridge - Y * 0.07 - Z * 0.03;
            m.tri(root - X * 0.14, top, root + X * 0.13, rgb(0x2a686d), LAMP);
        }
        prev = ridge;
    }
    for i in 0..7 {
        let x = m.rand(-0.5, 0.5);
        let p = shore + X * x - Y * (0.064 * i as f32) + Z * 0.08;
        let tint = rgb(0x3b7484).mix(rgb(0x57bacc), i as f32 / 7.);
        m.panel(p, X * (1.86 - 0.22 * i as f32), Y * 0.018, tint, LAMP);
    }
    for i in 0..5 {
        let r = 0.31 - i as f32 * 0.026;
        let a = foot + Y * (0.32 * i as f32);
        m.frustum(
            a,
            a + Y * 0.32,
            r,
            r - 0.026,
            if i % 2 == 0 { shell } else { red },
            MATTE,
            24,
        );
    }
    for y in [0.47, 1.08] {
        m.panel(foot + v(-0.05, y, 0.28), X * 0.041, Y * 0.084, blue, LAMP);
    }
    let deck = foot + Y * 1.6;
    m.frustum(deck, deck + Y * 0.09, 0.24, 0.32, blue, MATTE, 24);
    m.frustum(deck, deck + Y * 0.42, 0.175, 0.175, rgb(0xffdf80), LAMP, 16);
    for i in 0..6 {
        let p = deck + polar(i as f32 * TAU / 6.) * 0.179;
        m.rod(p, p + Y * 0.42, 0.022, blue, MATTE);
    }
    m.frustum(
        deck + Y * 0.42,
        deck + Y * 0.64,
        0.275,
        0.015,
        red,
        MATTE,
        24,
    );
    m.ball(deck + Y * 0.67, 0.048, blue, MATTE, 12);
}

fn seabirds(m: &mut Mesh) {
    for (x, y, r) in [
        (-9.3, 5.4, 0.62),
        (-8.2, 5.8, 0.41),
        (-8., 4.9, 0.32),
        (4.8, 4.23, 0.68),
        (6.1, 4.7, 0.51),
        (7.1, 4.54, 0.42),
    ] {
        m.anim(9, x);
        for side in [-1., 1.] {
            let start = m.base();
            for j in 0..=12 {
                let t = j as f32 / 12.;
                let pt = v(
                    x + side * t * r,
                    y + (0.31 * (t * PI).sin() + 0.09 * t) * r,
                    -10.,
                );
                m.point(pt, Z, rgb(0x285576), LAMP, t, 0.);
                m.point(
                    pt - Y * (0.14 * r * (1. - t)),
                    Z,
                    rgb(0x285576),
                    LAMP,
                    t,
                    1.,
                );
            }
            m.grid(start, 1, 12);
        }
    }
}

fn boats(m: &mut Mesh) {
    for (x, y, r, c) in [
        (-7., -2.34, 1.03, 0xff7156),
        (5.45, -2.14, 0.63, 0xf89938),
        (9.9, -2.22, 1.28, 0xfb6453),
        (-17., -1.97, 0.92, 0xffd690),
    ] {
        let b = v(x, y, -7.);
        m.anim(11, x);
        let (a, h) = (X * r, Y * r);
        m.quad(
            b - a * 0.38,
            b + a * 0.35,
            b + a * 0.54 + h * 0.14,
            b - a * 0.49 + h * 0.14,
            rgb(0x225574),
            LAMP,
        );
        m.tri(
            b - a * 0.013 + h * 0.19,
            b - a * 0.37 + h * 0.19,
            b - a * 0.013 + h * 1.37,
            rgb(0xfff6dd),
            LAMP,
        );
        m.tri(
            b + a * 0.03 + h * 0.19,
            b + a * 0.48 + h * 0.19,
            b + a * 0.03 + h * 1.18,
            rgb(c),
            LAMP,
        );
        m.panel(b - Y * 0.03, a * 0.71, h * 0.014, rgb(0xf4fbe4), LAMP);
        m.panel(b + h * 0.83, a * 0.015, h * 0.716, rgb(0x516e7d), LAMP);
        m.tri(
            b + h * 1.55,
            b + h * 1.4,
            b + h * 1.47 - a * 0.24,
            rgb(c),
            LAMP,
        );
        for i in 1..9 {
            let shift = m.rand(-0.19, 0.19);
            let p = b + a * shift - h * (i as f32 * 0.047);
            let tint = rgb(c).mix(rgb(0x2994ab), 0.4 + i as f32 * 0.065);
            m.panel(p, a * (0.32 - 0.027 * i as f32), h * 0.012, tint, LAMP);
        }
    }
}

fn road(m: &mut Mesh) {
    // Wheel radius 1.25, 240 revolutions, 60 repeats of ten pi.
    for i in 0..24 {
        let x = (i as f32 - 12.) * 10. * PI / 24.;
        m.anim(10, x);
        m.panel(v(x, -4.04, 0.), X * 0.41, Y * 0.034, rgb(0xfff5dc), LAMP);
        for _ in 0..10 {
            let y = m.rand(-5.4, -3.);
            let dx = m.rand(-0.6, 0.6);
            let r = m.rand(0.016, 0.084);
            m.panel(v(x + dx, y, 0.), X * r, Y * 0.009, rgb(0xdeac81), LAMP);
        }
    }
    for wheel in [-1., 1.] {
        m.anim(14, wheel);
        m.panel(v(0., 0., 0.), X * 0.68, Y * 0.113, rgb(0x41253b), HALO);
    }
}

pub fn model(m: &mut Mesh) {
    headland(m);
    seabirds(m);
    boats(m);
    road(m);
    bike::model(m);
    rider::model(m);
}
