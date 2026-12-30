//! Packages on the tilted carousel and illustrated winter postcards.
use crate::mesh::*;

const HONEY: u32 = 0xf0bd63;
const PEARL: u32 = 0xffe8b4;
const PINE_WRAP: u32 = 0x18534c;
const CRANBERRY: u32 = 0x971c38;

pub(super) fn model(m: &mut Mesh) {
    // Centers follow the inclined plane of the orbit. The smaller packages
    // are tucked between the larger ones rather than spaced uniformly.
    for (center, size, yaw, paper, sash) in [
        (v(-2.501, -2.301, -0.88), 0.104, -0.13, CRANBERRY, HONEY),
        (v(-2.133, -2.201, -1.28), 0.203, 0.45, HONEY, CRANBERRY),
        (v(-1.121, -2.092, -1.91), 0.177, -0.28, HONEY, CRANBERRY),
        (v(-0.614, -2.155, -1.64), 0.103, 0.27, HONEY, CRANBERRY),
        (v(0.662, -2.078, -2.03), 0.104, 0.36, HONEY, CRANBERRY),
        (v(0.905, -1.995, -2.38), 0.122, -0.37, PEARL, PINE_WRAP),
        (v(1.248, -2.156, -1.65), 0.156, 0.32, HONEY, CRANBERRY),
        (v(1.628, -2.149, -1.76), 0.119, -0.11, HONEY, CRANBERRY),
        (v(2.439, -2.236, -1.25), 0.147, -0.61, HONEY, CRANBERRY),
        (v(1.921, -2.546, 0.20), 0.135, 0.27, HONEY, CRANBERRY),
        (v(2.191, -2.977, 1.56), 0.148, -0.47, HONEY, PINE_WRAP),
        (v(1.748, -3.125, 2.00), 0.092, -0.42, CRANBERRY, HONEY),
        (v(-0.010, -3.363, 2.65), 0.179, 0.63, CRANBERRY, PEARL),
        (v(-0.529, -3.239, 2.31), 0.166, -0.27, HONEY, CRANBERRY),
        (v(-0.814, -3.106, 1.99), 0.089, -0.13, HONEY, PINE_WRAP),
        (v(-1.097, -3.032, 1.70), 0.147, 0.20, HONEY, CRANBERRY),
        (v(-2.177, -2.698, 0.75), 0.181, 0.23, HONEY, PINE_WRAP),
    ] {
        m.anim(20, yaw);
        parcel(m, center, size, yaw, rgb(paper), rgb(sash));
    }
    let blue = [0x182446, 0x293e51, 0x829dbc, 0x425d71, 0x182838, 0xe3e7ff];
    let pine = [0x142c27, 0x384e3f, 0x829f89, 0x506a52, 0x162f2b, 0xffdf9d];
    let teal = [0x102432, 0x304953, 0x86aaad, 0x527782, 0x132a32, 0xffdf9d];
    let wine = [0x391c37, 0x643749, 0xca917f, 0x905564, 0x301a31, 0xffd89c];
    let cards = [
        (v(-3.055, 0.089, 3.60), 0.202, 0.060, blue),
        (v(-2.861, -0.015, 3.90), 0.227, 0.087, wine),
        (v(-1.616, -0.046, 3.50), 0.166, 0.012, pine),
        (v(1.819, 0.699, 3.50), 0.172, -0.065, wine),
        (v(3.038, -0.100, 3.80), 0.203, -0.062, blue),
        (v(2.674, -0.681, 3.85), 0.227, -0.035, pine),
        (v(-0.195, -1.999, 4.00), 0.256, 0.040, teal),
    ];
    for (i, (p, radius, tilt, palette)) in cards.into_iter().enumerate() {
        m.anim(21, i as f32 * 2.4);
        postcard(m, p, radius, tilt, palette, i < 3);
    }
    m.anim(0, 0.);
}

fn parcel(m: &mut Mesh, p: V, r: f32, yaw: f32, paper: V, satin: V) {
    let (s, c) = yaw.sin_cos();
    let (sin, cos) = (0.245 + 0.12 * yaw).sin_cos();
    let x = v(c, -s * sin, s * cos) * r;
    let y = v(0., cos, sin) * r;
    let z = v(-s, -c * sin, c * cos) * r;
    let h = y * 0.89;
    for side in [1., -1.] {
        // The lid has a lip, a contact shadow and a continuous wrap.
        for (out, across) in [(z * side, x * side), (x * side, -z * side)] {
            m.panel(p + out, across, h, paper, GOLD);
            m.panel(
                p + out * 1.006 + h * 0.676,
                across,
                h * 0.02,
                paper * 0.4,
                MATTE,
            );
            m.panel(p + out * 1.012, across * 0.185, h, satin, SILK);
            m.panel(
                p + out * 1.028 + h * 0.85,
                across * 1.028,
                h * 0.15,
                paper * 1.08,
                GOLD,
            );
            m.panel(
                p + out * 1.036 + h * 0.85,
                across * 0.185,
                h * 0.15,
                satin,
                SILK,
            );
        }
        m.panel(p + h * side, z * 1.028, x * (1.028 * side), paper, GOLD);
        m.panel(p + h * (1.01 * side), z, x * (0.185 * side), satin, SILK);
        m.panel(p + h * (1.02 * side), z * 0.185, x * side, satin, SILK);
    }
    // Loop each ribbon out from the knot and roll it back on itself. The
    // changing width vector turns its bright edge towards the camera.
    let knot = p + y * 1.03;
    let gold = rgb(HONEY).mix(satin, 0.28);
    for sign in [1., -1.] {
        let along = (x * 0.87 + z * 0.49) * sign;
        let cross = (z * 0.87 - x * 0.49) * sign;
        let section = |t: f32| {
            let (sn, cs) = t.sin_cos();
            let center = knot + along * (0.28 * (1. - cs)) + y * (0.15 * sn + 0.06 * (1. - cs));
            let width = cross * (0.10 - 0.025 * cs) + y * (sn * 0.037);
            (center - width, center + width)
        };
        let (mut a, mut b) = section(0.);
        for j in 1..=16 {
            let (d, e) = section(TAU * j as f32 / 16.);
            m.quad(a, b, e, d, gold, SILK);
            a = d;
            b = e;
        }
        let end = p + h * 1.045 + along * 0.55 - cross * 0.50;
        m.tri(knot, end - along * 0.13, end + cross * 0.10, gold, SILK);
        m.tri(knot, end + cross * 0.10, end + along * 0.14, gold, SILK);
    }
    m.ball(knot, r * 0.143, gold, GOLD, 9);
}

fn postcard(m: &mut Mesh, p: V, r: f32, angle: f32, palette: [u32; 6], reverse: bool) {
    let [sky, horizon, light, shade, ridge, moon] = palette.map(rgb);
    let x = face(angle) * r;
    let y = face(angle + PI * 0.5) * r;
    let at = |u: f32, w: f32, layer: f32| p + x * u + y * w + Z * (0.0015 * layer);
    m.panel(p, x, y, rgb(0xfff9ee), LAMP);
    // Vertex colors interpolate the twilight sky without a texture download.
    let base = m.base();
    for (u, w, tint) in [
        (-0.94, -0.94, horizon),
        (0.94, -0.94, horizon),
        (-0.94, 0.94, sky),
        (0.94, 0.94, sky),
    ] {
        m.point(at(u, w, 1.), Z, tint, LAMP, 0., 0.);
    }
    m.grid(base, 1, 1);
    let center = at(if reverse { 0.36 } else { -0.25 }, 0.40, 2.);
    let disc = |t: f32| center + (x * t.cos() + y * t.sin()) * 0.187;
    for i in 0..20 {
        m.tri(
            center,
            disc(TAU * i as f32 / 20.),
            disc(TAU * (i + 1) as f32 / 20.),
            moon,
            LAMP,
        );
    }
    m.panel(at(0., -0.61, 3.), x * 0.94, y * 0.33, ridge, LAMP);
    // Each ridge is built from pairs of differently lit triangular faces.
    for (i, height) in [0.06, -0.17, 0.17, -0.06, 0.11, -0.12, 0.18]
        .into_iter()
        .enumerate()
    {
        let u = i as f32 * 0.265 - 0.795;
        let z = 4. + i as f32;
        let peak = at(u, height, z);
        let foot = at(u + 0.029, -0.54, z);
        m.tri(at((u - 0.21).max(-0.94), -0.28, z), foot, peak, light, LAMP);
        m.tri(foot, at((u + 0.19).min(0.94), -0.28, z), peak, shade, LAMP);
    }
    for i in -2..=2 {
        m.panel(
            at(i as f32 * 0.077, -0.82, 11.),
            x * 0.029,
            y * 0.011,
            moon * 0.57,
            LAMP,
        );
    }
}
