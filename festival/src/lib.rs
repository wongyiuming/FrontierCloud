//! Optional portal renderer. No window, input, identity or network imports.
#[cfg(all(feature = "christmas", not(feature = "ice")))]
mod christmas;
#[cfg(feature = "courtyard")]
mod couplets;
#[cfg(feature = "courtyard")]
mod courtyard;
#[cfg(feature = "courtyard")]
mod friends;
#[cfg(feature = "ice")]
mod ice;
mod mesh;
#[cfg(all(feature = "spring", not(feature = "courtyard")))]
mod spring;
use mesh::*;

#[link(wasm_import_module = "scene")]
extern "C" {
    fn upload(
        vertices: *const Vertex,
        count: usize,
        indices: *const u32,
        length: usize,
        background: usize,
    );
    fn shader(index: u32, text: *const u8, length: usize);
    fn camera(scale: f32, cx: f32, cy: f32, theta: f32, mood: f32, t: f32, sky: f32);
    #[cfg(all(feature = "spring", not(feature = "courtyard")))]
    fn pose(values: *const V, count: usize);
    fn pass(stage: u32, first: usize, length: usize);
}

const SPRING: bool = cfg!(feature = "spring");
const GLSL: [&str; 5] = [
    include_str!("geometry.vert"),
    include_str!("geometry.frag"),
    include_str!("screen.vert"),
    include_str!("sky.frag"),
    include_str!("finish.frag"),
];

fn model() -> Mesh {
    let mut m = Mesh::new();
    #[cfg(all(feature = "christmas", not(feature = "ice")))]
    christmas::model(&mut m);
    #[cfg(all(feature = "spring", not(feature = "courtyard")))]
    spring::model(&mut m);
    #[cfg(feature = "ice")]
    ice::model(&mut m);
    #[cfg(feature = "courtyard")]
    {
        courtyard::model(&mut m);
        couplets::model(&mut m);
        friends::model(&mut m);
    }
    m
}

#[no_mangle]
pub extern "C" fn init() -> usize {
    let m = model();
    let mut light = Vec::new();
    let mut solids = Vec::with_capacity(m.indices.len());
    let mut moving = Vec::new();
    for tri in m.indices.chunks_exact(3) {
        if m.vertices[tri[0] as usize].billboard() {
            light.extend_from_slice(tri);
        } else if m.vertices[tri[0] as usize].fixed() {
            solids.extend_from_slice(tri);
        } else {
            moving.extend_from_slice(tri);
        }
    }
    let fixed = solids.len();
    solids.extend_from_slice(&moving);
    let split = solids.len();
    solids.extend_from_slice(&light);
    unsafe {
        for (i, src) in GLSL.iter().enumerate() {
            shader(i as _, src.as_ptr(), src.len());
        }
        upload(
            m.vertices.as_ptr(),
            m.vertices.len(),
            solids.as_ptr(),
            solids.len(),
            fixed,
        );
    }
    split
}

// A slow, closed three-minute cycle with offset, independently timed accents.
#[no_mangle]
pub extern "C" fn frame(seconds: f32, aspect: f32, dinner: bool, count: usize, stacked: bool) {
    let t = seconds.rem_euclid(180.);
    #[cfg(all(feature = "spring", not(feature = "courtyard")))]
    let phase = t * TAU / 180.;
    let choir = if SPRING {
        pulse(t, 54., 11.) + pulse(t, 138., 9.)
    } else {
        pulse(t, 36., 7.) + pulse(t, 125., 9.)
    };
    let available = if dinner || stacked { 1. } else { 0.625 };
    let width = if SPRING { 11.45 } else { 7.6 };
    let scale = if !dinner && stacked {
        // Leave the controls and the start of the form free in a stacked layout.
        (aspect * 7.5 / width).min(0.347)
    } else {
        (aspect * available * 10. / width).min(1.)
    };
    let x = if dinner || stacked { 0. } else { -0.37 };
    let y = if !dinner && stacked {
        0.807 - scale * 0.88
    } else {
        0.
    };
    let yaw = if dinner { 0.0 } else { 0.013 };
    unsafe {
        let scene = if cfg!(feature = "ice") {
            2.
        } else if cfg!(feature = "courtyard") {
            3.
        } else {
            SPRING as u8 as f32
        };
        camera(scale, x, y, yaw, choir, t, scene);
        #[cfg(all(feature = "spring", not(feature = "courtyard")))]
        {
            let rig = spring::spine(phase);
            pose(rig.as_ptr(), rig.len());
        }
        pass(0, 0, 0);
        pass(1, 0, count);
        pass(2, count, 0);
        pass(3, 0, 0);
    }
}
fn pulse(t: f32, center: f32, width: f32) -> f32 {
    (0.5 + 0.5 * ((t - center) / width).clamp(-1., 1.).mul_add(PI, 0.).cos()).powi(2)
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn finite_geometry() {
        let m = model();
        assert!(m.vertices.len() > 15000);
        assert!(m.indices.iter().all(|&i| (i as usize) < m.vertices.len()));
        for a in &m.vertices {
            assert!(a.p.length().is_finite() && a.n.length().is_finite());
        }
    }
}
