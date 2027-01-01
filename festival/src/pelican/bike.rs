//! A step-through postal bicycle, built in the rider's local coordinates.
use crate::mesh::*;

const REAR: V = v(-1.65, -2.10, 0.);
const FRONT: V = v(1.65, -2.10, 0.);
const CRANK: V = v(-0.23, -1.84, 0.);
const ENAMEL: u32 = 0xe83322;
const BRASS: u32 = 0xffbe4e;
const CHROME: u32 = 0xd7ecf0;
const CREAM: u32 = 0xffedbf;
const RUBBER: u32 = 0x192841;
const LEATHER: u32 = 0x8b371c;

// Sweep an oval section in the wheel plane. Sharing the seam normals keeps
// the tire and rims smooth even in close views.
fn arc(
    m: &mut Mesh,
    center: V,
    radius: f32,
    section: (f32, f32),
    range: (f32, f32),
    color: u32,
    mat: f32,
) {
    let start = m.base();
    let count = (radius * (range.1 - range.0) * 15.).ceil().max(24.) as usize;
    let slices = if section.0 > 0.04 { 16 } else { 8 };
    for i in 0..=count {
        let t = i as f32 / count as f32;
        let radial = face(range.0 + t * (range.1 - range.0));
        for j in 0..=slices {
            let u = j as f32 / slices as f32;
            let (s, c) = (TAU * u).sin_cos();
            let p = center + radial * (radius + section.0 * c) + Z * (section.1 * s);
            let n = (radial * (section.1 * c) + Z * (section.0 * s)).unit();
            m.point(p, n, rgb(color), mat, t, u);
        }
    }
    m.grid(start, slices, count);
}

fn rim(m: &mut Mesh, center: V, r: f32, w: f32, color: u32, material: f32) {
    arc(m, center, r, (w, w), (0., TAU), color, material);
}

fn wheel(m: &mut Mesh, side: f32, center: V) {
    m.anim(7, side);
    rim(m, center, 1.149, 0.101, RUBBER, MATTE);
    arc(m, center, 1.117, (0.065, 0.104), (0., TAU), CREAM, MATTE);
    rim(m, center, 1.045, 0.046, CHROME, GOLD);
    for s in [-1., 1.] {
        rim(m, center + Z * (s * 0.045), 1.037, 0.012, 0x356079, GOLD);
        m.orb(
            center + Z * (s * 0.102),
            v(0.124, 0.124, 0.038),
            rgb(BRASS),
            GOLD,
            20,
        );
    }
    m.frustum(
        center - Z * 0.11,
        center + Z * 0.11,
        0.073,
        0.073,
        rgb(CHROME),
        GOLD,
        16,
    );
    // Leave daylight between the crossed spokes on small displays.
    for i in 0..20 {
        let a = i as f32 * TAU / 20.;
        let s = if i % 2 == 0 { 1. } else { -1. };
        let end = center + face(a) * 1.02;
        let start = center + face(a + s * 0.93) * 0.10 + Z * (s * 0.103);
        m.rod(start, end, 0.01, rgb(0xacc1c8), GOLD);
        m.rod(end - face(a) * 0.058, end, 0.014, rgb(BRASS), GOLD);
        if (side > 0. && i == 5) || (side < 0. && i == 15) {
            let p = start.mix(end, 0.79);
            m.orb(p, v(0.118, 0.054, 0.031), rgb(0xb05817), GOLD, 14);
            m.orb(
                p + Z * 0.016,
                v(0.103, 0.041, 0.024),
                rgb(0xffb52c),
                LAMP,
                14,
            );
        }
    }
    m.anim(1, 0.);
    let range = if side > 0. {
        (0.49, 2.98)
    } else {
        (0.28, 3.52)
    };
    arc(m, center, 1.343, (0.052, 0.147), range, ENAMEL, GOLD);
    for s in [-1., 1.] {
        arc(
            m,
            center + Z * (s * 0.144),
            1.343,
            (0.012, 0.012),
            range,
            BRASS,
            GOLD,
        );
        let axle = center + Z * (s * 0.187);
        let brace = center + face(if side > 0. { 0.57 } else { 3.29 }) * 1.337 + Z * (s * 0.141);
        m.rod(axle, brace, 0.015, rgb(CHROME), GOLD);
        m.ball(brace, 0.031, rgb(BRASS), GOLD, 10);
        m.ball(axle, 0.088, rgb(ENAMEL), GOLD, 16);
        m.ball(axle + Z * (s * 0.065), 0.052, rgb(CHROME), GOLD, 12);
    }
    for angle in [range.0, range.1] {
        m.orb(
            center + face(angle) * 1.343,
            v(0.059, 0.056, 0.148),
            rgb(BRASS),
            GOLD,
            16,
        );
    }
}

fn tube(m: &mut Mesh, a: V, b: V, r: f32, color: u32) {
    m.frustum(a, b, r, r, rgb(color), GOLD, 16);
}

fn frame(m: &mut Mesh) {
    let seat = v(-0.635, -0.219, 0.);
    let head = v(1.148, -0.046, 0.);
    let fork = v(1.309, -0.707, 0.);
    for s in [-1., 1.] {
        let rear = REAR + Z * (s * 0.183);
        let stay = rear.mix(seat - Y * 0.17, 0.75) + Z * (s * 0.162);
        tube(m, rear, stay, 0.047, ENAMEL);
        m.ball(stay, 0.048, rgb(ENAMEL), GOLD, 12);
        tube(m, stay, seat - Y * 0.17, 0.047, ENAMEL);
        tube(m, rear, CRANK + Z * (s * 0.149), 0.048, ENAMEL);
        let front = FRONT + Z * (s * 0.183);
        let shoulder = fork + Z * (s * 0.175);
        let knee = front + v(-0.145, 0.35, 0.);
        tube(m, shoulder, knee, 0.063, ENAMEL);
        m.ball(knee, 0.064, rgb(ENAMEL), GOLD, 12);
        m.frustum(knee, front, 0.063, 0.037, rgb(ENAMEL), GOLD, 16);
        tube(m, shoulder, shoulder.mix(knee, 0.13), 0.071, CHROME);
        tube(
            m,
            shoulder.mix(knee, 0.18),
            shoulder.mix(knee, 0.214),
            0.066,
            BRASS,
        );
    }
    m.orb(fork, v(0.119, 0.098, 0.251), rgb(ENAMEL), GOLD, 20);
    // A low top tube with brass lugs and an ivory inset.
    let low = CRANK.mix(seat, 0.23);
    let high = head.mix(fork, 0.39);
    for (a, b, r) in [
        (CRANK, seat, 0.084),
        (head, fork, 0.113),
        (CRANK, fork, 0.092),
        (low, high, 0.064),
    ] {
        tube(m, a, b, r, ENAMEL);
        for (base, end) in [(a, b), (b, a)] {
            let collar = r / (end - base).length();
            tube(m, base, base.mix(end, collar), r * 1.12, BRASS);
            tube(
                m,
                base.mix(end, collar * 1.42),
                base.mix(end, collar * 1.68),
                r * 1.04,
                CREAM,
            );
        }
    }
    tube(m, low.mix(high, 0.48), low.mix(high, 0.85), 0.067, CREAM);
    for t in [0.51, 0.54, 0.78, 0.81] {
        tube(m, low.mix(high, t), low.mix(high, t + 0.009), 0.069, ENAMEL);
    }
    // Riveted sprung leather saddle.
    tube(m, seat, v(-0.68, -0.044, 0.), 0.057, CHROME);
    m.orb(
        v(-0.68, -0.056, 0.),
        v(0.39, 0.106, 0.269),
        rgb(LEATHER),
        MATTE,
        36,
    );
    m.orb(
        v(-0.68, -0.081, 0.),
        v(0.391, 0.042, 0.277),
        rgb(BRASS),
        GOLD,
        32,
    );
    for s in [-1., 1.] {
        for x in [-0.23, -0.145, 0.19] {
            let z = 0.27_f32 * (1. - (x / 0.39_f32).powi(2)).sqrt();
            m.ball(v(x - 0.68, -0.052, s * z), 0.017, rgb(BRASS), GOLD, 10);
        }
    }
}

// A continuous clockwise path. The shader moves the links by arc length in
// pitches, so the pins travel at the same speed on the straights and bends.
const CHAIN: f32 = 16.;
const PITCH: f32 = 0.100_166_77; // 44 links at the given axle spacing.
const SMALL: f32 = 10. * PITCH / TAU;
const LARGE: f32 = 20. * PITCH / TAU;

fn chain_row(m: &mut Mesh, p: V, out: V, distance: f32) {
    for i in 0..=8 {
        let (s, c) = (TAU * i as f32 / 8.).sin_cos();
        let x = p + out * (0.03 * c) + Z * (0.021 * s);
        let n = (out * (0.7 * c) + Z * s).unit();
        m.point(x, n, rgb(RUBBER), CHAIN, distance / PITCH, c);
    }
}

fn teeth(m: &mut Mesh, center: V, count: usize, radius: f32, angle: f32) {
    for i in 0..count {
        let ray = face(angle + TAU * i as f32 / count as f32);
        let a = center + ray * (radius - 0.065);
        let b = center + ray * (radius - 0.009);
        m.frustum(a, b, 0.03, 0.016, rgb(CHROME), GOLD, 6);
    }
}

fn drive(m: &mut Mesh) {
    let cog = CRANK + Z * 0.253;
    let hub = REAR + Z * 0.253;
    let axis = cog - hub;
    let slope = axis.y.atan2(axis.x);
    let spread = ((SMALL - LARGE) / axis.length()).acos();
    let top = slope + spread;
    let bottom = slope - spread;
    let span = (axis.dot(axis) - (LARGE - SMALL).powi(2)).sqrt();
    let start = m.base();
    chain_row(m, hub + face(top) * SMALL, face(top), 0.);
    let mut distance = 0.;
    for (center, r, from, to, steps) in [
        (cog, LARGE, top, bottom, 32),
        (hub, SMALL, bottom, top - TAU, 16),
    ] {
        distance += span;
        for i in 0..=steps {
            let a = (from - to) * i as f32 / steps as f32;
            let out = face(from - a);
            chain_row(m, center + out * r, out, distance + a * r);
        }
        distance += (from - to) * r;
    }
    m.grid(start, 8, (m.base() - start) as usize / 9 - 1);
    // Teeth meet the gaps between pins, including the crank's rest angle.
    m.anim(7, -1.);
    teeth(m, hub, 10, SMALL, top);
    m.orb(hub, v(0.128, 0.128, 0.036), rgb(BRASS), GOLD, 24);
    m.ball(hub + Z * 0.015, 0.075, rgb(RUBBER), GOLD, 16);
    m.anim(8, 0.);
    teeth(m, cog, 20, LARGE, top + span / LARGE - 0.44);
    rim(m, cog, LARGE - 0.064, 0.032, BRASS, GOLD);
    for i in 0..5 {
        let ray = face(i as f32 * TAU / 5.);
        tube(m, cog, cog + ray * (LARGE - 0.064), 0.034, BRASS);
        m.ball(cog + ray * 0.225 + Z * 0.026, 0.02, rgb(CHROME), GOLD, 8);
    }
    for s in [-1., 1.] {
        let p = CRANK + Z * (s * 0.315);
        let foot = p + X * (s * 0.53);
        m.anim(8, 0.);
        m.orb(p, v(0.123, 0.123, 0.089), rgb(BRASS), GOLD, 16);
        tube(m, p, foot, 0.049, CHROME);
        m.ball(p + Z * (s * 0.079), 0.054, rgb(RUBBER), GOLD, 12);
        m.ball(foot, 0.064, rgb(BRASS), GOLD, 14);
        m.anim(6, 0.);
        let pedal = CRANK + Z * (s * 0.38);
        m.cuboid(pedal, v(0.163, 0.046, 0.128), rgb(RUBBER), MATTE);
        m.cuboid(
            pedal + Z * (s * 0.128),
            v(0.111, 0.023, 0.009),
            rgb(0xffae35),
            LAMP,
        );
    }
    m.anim(1, 0.);
}

fn bars(m: &mut Mesh) {
    let neck = v(1.075, 0.232, 0.);
    let center = v(1.36, 0.317, 0.);
    tube(m, v(1.149, -0.049, 0.), neck, 0.063, CHROME);
    tube(m, neck, center, 0.06, CHROME);
    m.ball(neck, 0.079, rgb(BRASS), GOLD, 16);
    m.ball(center, 0.091, rgb(BRASS), GOLD, 16);
    for s in [-1., 1.] {
        let elbow = center + Z * (s * 0.343);
        let grip = v(1.17, 0.42, s * 0.53);
        tube(m, center, elbow, 0.042, CHROME);
        m.ball(elbow, 0.046, rgb(CHROME), GOLD, 12);
        tube(m, elbow, grip, 0.043, CHROME);
        let end = grip - X * 0.135;
        tube(m, grip + X * 0.054, end, 0.072, LEATHER);
        m.ball(end, 0.074, rgb(BRASS), GOLD, 14);
    }
    let bell = center + Z * 0.245 + Y * 0.064;
    m.orb(bell, v(0.134, 0.036, 0.134), rgb(RUBBER), MATTE, 20);
    m.orb(
        bell + Y * 0.027,
        v(0.124, 0.109, 0.124),
        rgb(BRASS),
        GOLD,
        22,
    );
    m.ball(bell + Y * 0.136, 0.026, rgb(CHROME), GOLD, 12);
    // A bowed brake housing joins the lever to the front fork.
    let lever = v(1.38, 0.29, 0.384);
    let tip = v(1.16, 0.25, 0.542);
    tube(m, lever, tip, 0.023, CHROME);
    m.ball(tip, 0.029, rgb(CHROME), GOLD, 10);
    m.ball(lever, 0.049, rgb(BRASS), GOLD, 12);
    let bow = v(2.31, 0.102, -0.043);
    let anchor = v(1.321, -0.678, 0.12);
    let mut last = lever;
    for i in 1..=18 {
        let t = i as f32 / 18.;
        let pt = lever.mix(bow, t).mix(bow.mix(anchor, t), t);
        m.rod(last, pt, 0.016, rgb(RUBBER), MATTE);
        last = pt;
    }
    let lamp = v(1.65, -0.35, 0.);
    tube(m, v(1.31, -0.65, 0.), lamp, 0.049, CHROME);
    m.orb(lamp, v(0.259, 0.198, 0.18), rgb(ENAMEL), GOLD, 32);
    tube(m, lamp + X * 0.09, lamp + X * 0.168, 0.183, BRASS);
    tube(m, lamp + X * 0.147, lamp + X * 0.168, 0.187, CHROME);
    m.orb(
        lamp + X * 0.164,
        v(0.091, 0.163, 0.163),
        rgb(0xffefbf),
        LAMP,
        24,
    );
}

// Cut the body and flap from rounded panels with raised leather piping.
fn leather(m: &mut Mesh, p: V, half: V, r: f32, color: u32) {
    let top = p + Z * half.z;
    let back = p - Z * half.z;
    let mut last = v(half.x, -half.y + r, 0.);
    for (i, (x, y)) in [(1., 1.), (-1., 1.), (-1., -1.), (1., -1.)]
        .into_iter()
        .enumerate()
    {
        let corner = v(x * (half.x - r), y * (half.y - r), 0.);
        for j in 0..=5 {
            let a = (5 * i + j) as f32 * TAU / 20.;
            let next = corner + face(a) * r;
            m.tri(top, top + last, top + next, rgb(color), MATTE);
            m.tri(back, back + next, back + last, rgb(color), MATTE);
            m.quad(
                top + last,
                back + last,
                back + next,
                top + next,
                rgb(color) * 0.86,
                MATTE,
            );
            m.rod(top + last, top + next, 0.012, rgb(LEATHER), MATTE);
            last = next;
        }
    }
}

fn satchel(m: &mut Mesh) {
    let p = v(-2.002, -0.208, 0.);
    m.cuboid(p - Y * 0.398, v(0.813, 0.035, 0.319), rgb(LEATHER), WOOD);
    for s in [-1., 1.] {
        let rail = p + Z * (s * 0.313) - Y * 0.398;
        tube(m, rail - X * 0.812, rail + X * 0.812, 0.044, BRASS);
        for offset in [-0.627, 0.472] {
            tube(m, rail + X * offset, REAR + Z * (s * 0.176), 0.026, CHROME);
        }
    }
    m.orb(
        v(-2.817, -0.584, 0.),
        v(0.092, 0.081, 0.199),
        rgb(0xff3316),
        GLASS,
        18,
    );
    leather(m, p, v(0.593, 0.357, 0.266), 0.103, 0xa94720);
    leather(m, p + Y * 0.17, v(0.613, 0.211, 0.28), 0.115, 0xe78232);
    arc(
        m,
        p + Y * 0.297,
        0.218,
        (0.024, 0.05),
        (0.32, PI - 0.32),
        LEATHER,
        MATTE,
    );
    for s in [-1., 1.] {
        let strap = p + X * (s * 0.424);
        m.cuboid(strap, v(0.055, 0.391, 0.293), rgb(LEATHER), MATTE);
        let clasp = strap + Z * 0.294;
        m.cuboid(clasp, v(0.076, 0.081, 0.017), rgb(BRASS), GOLD);
        m.cuboid(
            clasp + Z * 0.016,
            v(0.047, 0.051, 0.01),
            rgb(LEATHER),
            MATTE,
        );
        m.ball(clasp + Z * 0.03, 0.017, rgb(BRASS), GOLD, 10);
        for offset in [-0.263, 0.288] {
            m.ball(strap + Z * 0.293 + Y * offset, 0.022, rgb(BRASS), GOLD, 10);
        }
    }
    // Enamel envelope badge with a red wax seal.
    let badge = p + Y * 0.161 + Z * 0.284;
    m.panel(badge, X * 0.238, Y * 0.143, rgb(CREAM), MATTE);
    let seal = badge - Y * 0.038 + Z * 0.005;
    for s in [-1., 1.] {
        m.rod(
            seal,
            badge + X * (s * 0.235) + Y * 0.14,
            0.011,
            rgb(LEATHER),
            MATTE,
        );
    }
    m.ball(seal, 0.052, rgb(ENAMEL), GOLD, 16);
}

pub fn model(m: &mut Mesh) {
    wheel(m, -1., REAR);
    wheel(m, 1., FRONT);
    frame(m);
    drive(m);
    bars(m);
    satchel(m);
}

#[test]
fn chain_closes_on_a_matching_pair_of_links() {
    let spacing = (CRANK - REAR).length();
    let tilt = ((LARGE - SMALL) / spacing).asin();
    let straight = spacing * tilt.cos();
    let front_wrap = LARGE * (PI + 2. * tilt);
    let rear_wrap = SMALL * (PI - 2. * tilt);
    let links = (straight * 2. + front_wrap + rear_wrap) / PITCH;
    assert!((links - 44.).abs() < 0.0001);
    assert_eq!(LARGE, 2. * SMALL);
}
