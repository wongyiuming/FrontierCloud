use crate::mesh::*;
mod bike;
mod rider;

fn seabirds(m: &mut Mesh) {
    for (x, y, r) in [
        (-9.3, 5.4, 0.62),
        (-8.2, 5.8, 0.41),
        (-8., 4.9, 0.32),
        (4.8, 4.23, 0.48),
        (6.1, 4.7, 0.38),
        (7.1, 4.54, 0.27),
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
                    pt - Y * (0.11 * r * (1. - t)),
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
        (5.85, -1.81, 0.73, 0xf89938),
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
    }
}

fn road(m: &mut Mesh) {
    // Wheel radius 1.25, 144 revolutions, 36 repeats of ten pi.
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
}

pub fn model(m: &mut Mesh) {
    seabirds(m);
    boats(m);
    road(m);
    bike::model(m);
    rider::model(m);
}
