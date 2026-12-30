use super::*;

// The distant ridges only receive diffuse skylight. The material bypasses the
// moving, warm lights around the tree.
const DISTANT: f32 = 14.;

// Lay out a continuous skyline in a 720-unit composition, then place its
// crests and foothills on separate depth planes along the camera rays.
fn at(x: f32, y: f32, z: f32) -> V {
    let s = (1. - z / 25.) / 72.;
    // The last summits merge into the horizon on panoramic displays.
    let edge = ((x.abs() - 765.) / 125.).clamp(0., 1.);
    let y = y + (532. - y) * edge * edge * (3. - 2. * edge);
    v(x * s, (360. - y) * s, z)
}

fn alpine(m: &mut Mesh) {
    let divide = [
        (-918., 414.),
        (-783., 398.),
        (-736., 364.),
        (-702., 386.),
        (-680., 379.),
        (-648., 407.),
        (-625., 401.),
        (-584., 366.),
        (-572., 373.),
        (-549., 350.),
        (-519., 379.),
        (-509., 374.),
        (-487., 391.),
        (-470., 389.),
        (-425., 425.),
        (-399., 403.),
        (-387., 404.),
        (-337., 373.),
        (-320., 388.),
        (-286., 361.),
        (-268., 368.),
        (-251., 345.),
        (-227., 362.),
        (-220., 359.),
        (-183., 399.),
        (-141., 418.),
        (-101., 393.),
        (-58., 400.),
        (16., 373.),
        (79., 412.),
        (98., 408.),
        (148., 376.),
        (162., 381.),
        (196., 354.),
        (212., 372.),
        (224., 370.),
        (257., 396.),
        (280., 391.),
        (319., 422.),
        (342., 418.),
        (364., 398.),
        (384., 405.),
        (413., 378.),
        (433., 387.),
        (479., 351.),
        (495., 362.),
        (500., 357.),
        (533., 390.),
        (548., 387.),
        (588., 415.),
        (607., 401.),
        (621., 402.),
        (674., 358.),
        (698., 382.),
        (740., 374.),
        (836., 422.),
        (918., 397.),
    ];
    let mut last = None;
    for (x, y) in divide {
        let exposure = ((426. - y) / 70.0_f32).clamp(0., 1.);
        let drift = (x * 0.039_f32).sin();
        let ice = 3. + exposure * m.rand(7., 47.);
        let shoulder = x + 23. * drift - 14.;
        let a = at(x, y, -21.5);
        let b = at(x + (shoulder - x) * ice / 84., y + ice, -20.);
        let c = at(shoulder, 457. - 23. * exposure + m.rand(-8., 10.), -18.);
        let d = at(shoulder + 10. * drift, 508., -16.);
        if let Some((height, p, q, r, s)) = last {
            let lit = height > y;
            let snow = rgb(if lit { 0x32616d } else { 0x16354a }) * m.rand(0.74, 1.17);
            let rock = rgb(if lit { 0x112d42 } else { 0x091d33 }) * m.rand(0.86, 1.2);
            let shade = rgb(0x0c2237);
            m.tri(p, q, a, snow, DISTANT);
            m.tri(a, q, b, snow * 0.83, DISTANT);
            m.tri(q, r, b, rock, DISTANT);
            m.tri(b, r, c, rock.mix(shade, 0.48), DISTANT);
            m.quad(r, s, d, c, shade, DISTANT);
        }
        last = Some((y, a, b, c, d));
    }
}

fn foothills(m: &mut Mesh) {
    let mut last = None;
    for i in -18..=18 {
        let x = i as f32 * 52. + m.rand(-16., 16.);
        let y = 435. + 17. * (0.012 * x + 1.).sin() + 6. * (0.027 * x).cos() + m.rand(-6., 6.);
        let a = at(x, y, -15.);
        let b = at(x - 29., y + m.rand(7., 35.), -14.5);
        let c = at(x - 47., 516., -14.);
        if let Some((p, q, r)) = last {
            let color = rgb(0x163a50) * m.rand(0.81, 1.13);
            m.tri(p, q, a, color, DISTANT);
            m.tri(a, q, b, color * 0.84, DISTANT);
            m.quad(q, r, c, b, rgb(0x102b40), DISTANT);
        }
        last = Some((a, b, c));
    }
}

fn forest(m: &mut Mesh, layer: f32, tint: u32) {
    let z = -12.8 + 2.8 * layer;
    let mut x = -915.;
    let mut last = None;
    while x < 900. {
        let slope = 7. * (x * 0.018_f32 + layer).sin() + 3. * (x * 0.057).cos();
        let y = 488. + 15. * layer + slope;
        let ink = rgb(tint) * m.rand(0.87, 1.13);
        let a = at(x, y, z);
        let b = at(
            x,
            532. + (x * 0.018 + 2.).sin() * 8. + 5. * (x * 0.047).cos(),
            z,
        );
        if let Some((p, q)) = last {
            m.quad(p, q, b, a, rgb(tint), DISTANT);
        }
        last = Some((a, b));
        // The trees grow taller and less tightly packed towards the viewer.
        let edge = (x.abs() / 640.).min(1.);
        let h = (30. + 9. * layer + 20. * edge * edge) * m.rand(0.39, 1.25);
        let width = h * m.rand(0.17, 0.28);
        let lean = h * m.rand(-0.047, 0.047);
        let tiers = 4 + (h / 23.) as usize;
        for j in 0..tiers {
            let t = j as f32 / tiers as f32;
            let w = width * (0.29 + t);
            let crown = x + lean * (1. - t);
            let top = y - h * (1. - t);
            let bottom = top + h * (0.155 + 1. / tiers as f32);
            let left = crown - w * m.rand(0.67, 1.08);
            let right = crown + w * m.rand(0.67, 1.08);
            m.tri(
                at(crown, top, z),
                at(left, bottom, z),
                at(right, bottom - h * 0.042, z),
                ink,
                DISTANT,
            );
        }
        x += m.rand(3., 8.) + 4.2 * layer;
    }
}

pub(super) fn landscape(m: &mut Mesh) {
    m.anim(0, 0.);
    alpine(m);
    foothills(m);
    forest(m, 0., 0x123248);
    forest(m, 1., 0x0c2639);
    forest(m, 2., 0x071626);
}
