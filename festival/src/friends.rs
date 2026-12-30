//! Two guests at the New Year gate. Coordinates are relative to each
//! figure's feet. Surface colors include the shadows cast by small details.
use crate::mesh::*;

const PLUSH: f32 = 26.;
const SATIN: f32 = 27.;
const CREAM: u32 = 0xfff0d5;
const GINGER: u32 = 0xf4732f;
const COCOA: u32 = 0x5b2725;
const INK: u32 = 0x301629;
const VERMILION: u32 = 0xfa2032;
const ROUGE: u32 = 0xb00831;
const JADE: u32 = 0x10a798;
const TEAL: u32 = 0x04545a;
const HONEY: u32 = 0xffbb40;
const THREAD: u32 = 0xffda77;
const PEARL: u32 = 0xfff6cb;
const SIDES: [f32; 2] = [-1., 1.];

fn smooth(a: f32, b: f32, x: f32) -> f32 {
    let k = ((x - a) / (b - a)).clamp(0., 1.);
    k * k * (3. - 2. * k)
}

// Estimate tangents on the actual curved surface, including elliptic
// cross sections. Offset pole samples to avoid a collapsed tangent.
fn patch(
    m: &mut Mesh,
    cols: usize,
    rows: usize,
    mat: f32,
    shape: impl Fn(f32, f32) -> V,
    dye: impl Fn(V, f32, f32) -> V,
) {
    let first = m.base();
    for j in 0..=rows {
        let t = j as f32 / rows as f32;
        let h = t.clamp(0.002, 0.998);
        for i in 0..=cols {
            let u = i as f32 / cols as f32;
            let p = shape(u, t);
            let dx = shape(u + 0.001, h) - shape(u - 0.001, h);
            let dy = shape(u, h + 0.001) - shape(u, h - 0.001);
            let n = dx.unit().cross(dy.unit()).unit();
            m.point(p, n, dye(p, u, t), mat, u, t);
        }
    }
    m.grid(first, cols, rows);
}

// Parallel-transport a circular section to keep the embroidery continuous
// around tight turns. The same sweep also builds the curved sleeves and tail.
fn sweep(
    m: &mut Mesh,
    steps: usize,
    sides: usize,
    mat: f32,
    path: impl Fn(f32) -> V,
    radius: impl Fn(f32) -> f32,
    color: impl Fn(f32, f32) -> V,
) {
    let first = m.base();
    let mut normal = Z;
    for i in 0..=steps {
        let t = i as f32 / steps as f32;
        let axis = (path((t + 0.001).min(1.)) - path((t - 0.001).max(0.))).unit();
        if normal.dot(axis).abs() > 0.98 {
            normal = if axis.x.abs() > 0.9 { Y } else { X };
        }
        let across = axis.cross(normal).unit();
        normal = across.cross(axis);
        let p = path(t);
        let r = radius(t);
        for j in 0..=sides {
            let u = j as f32 / sides as f32;
            let (s, c) = (TAU * u).sin_cos();
            let n = normal * c + across * s;
            m.point(p + n * r, n, color(t, u), mat, u, t);
        }
    }
    m.grid(first, sides, steps);
}

fn cord(m: &mut Mesh, steps: usize, r: f32, color: u32, mat: f32, path: impl Fn(f32) -> V) {
    sweep(m, steps, 6, mat, path, |_| r, |_, _| rgb(color));
}

fn oval(m: &mut Mesh, p: V, r: V, angle: f32, color: u32, mat: f32, cols: usize) {
    let x = face(angle);
    let y = Z.cross(x);
    let start = m.vertices.len();
    m.orb(p, r, rgb(color), mat, cols);
    let turn = |a: V| x * a.x + y * a.y + Z * a.z;
    for a in &mut m.vertices[start..] {
        a.p = p + turn(a.p - p);
        a.n = turn(a.n);
    }
}

const FACE_Y: f32 = 2.405;
const EYE_Y: f32 = 2.325;

// Full cheeks and a slightly flattened chin give the two faces a shared
// silhouette. Sample the same profile for the face and the painted accents.
fn profile(y: f32) -> V {
    let k = (y - FACE_Y) / 0.86;
    let r = (1. - k * k).max(0.).powf(0.455);
    v(1.061 * r * (1. - 0.122 * k), y, 0.824 * r)
}

fn skin(x: f32, y: f32) -> V {
    let r = profile(y);
    v(x, y, r.z * (1. - (x / r.x).powi(2)).max(0.).sqrt())
}

fn head(m: &mut Mesh, rabbit: bool) {
    patch(
        m,
        120,
        56,
        PLUSH,
        |u, t| {
            let (s, c) = (u * TAU).sin_cos();
            let r = profile(FACE_Y - 0.86 * (PI * t).cos());
            v(s * r.x, r.y, c * r.z)
        },
        |p, _, _| {
            let x = p.x.abs();
            let y = p.y - FACE_Y;
            let front = smooth(0., 0.31, p.z);
            let mut col = rgb(CREAM);
            if !rabbit {
                // Russet mask, dark tear tracks, sweeping ivory cheeks.
                let mask = ((x - 0.405 + y * 0.34) / 0.295).powi(2) + ((y + 0.13) / 0.31).powi(2);
                let brow = ((x - 0.404 + y * 0.25) / 0.126).powi(2)
                    + ((y - 0.195 - 0.14 * x) / 0.087).powi(2);
                let cheek = -0.29 + 0.47 * smooth(0.5, 1.02, x) - 0.135 * smooth(0.18, 0.51, x);
                col = rgb(GINGER).mix(rgb(0xa8301c), smooth(1.7, 0.7, mask) * front);
                col = col.mix(rgb(CREAM), smooth(1.7, 0.55, brow) * front);
                col = col.mix(rgb(CREAM), smooth(cheek + 0.04, cheek - 0.05, y));
                col = col * (1. - 0.25 * smooth(0.44, 0.7, y));
            }
            let blush = ((x - 0.659) / 0.191).powi(2) + ((y + 0.259) / 0.108).powi(2);
            let shadow = smooth(-0.5, -0.85, y);
            col.mix(rgb(0xff717b), front * smooth(1.74, 0.12, blush) * 0.88)
                .mix(rgb(0xffaa79), shadow * 0.24)
        },
    );
    for side in SIDES {
        eye(m, side, rabbit);
        for j in [-0.043, 0.034] {
            cord(m, 4, 0.012, 0xffded0, PLUSH, |t| {
                skin(side * (0.672 + j + 0.036 * t), 2.11 + 0.059 * t) + Z * 0.009
            });
        }
    }
    smile(m, rabbit);
}

fn eye(m: &mut Mesh, side: f32, rabbit: bool) {
    let x = side * 0.399;
    let center = skin(x, EYE_Y);
    let r = if rabbit { 0.135 } else { 0.153 };
    let normal = v(x * 0.67, -0.07, 1.).unit();
    let right = Y.cross(normal).unit();
    let up = normal.cross(right);
    let point = |dx: f32, dy: f32, depth: f32| center + (right * dx + up * dy + normal * depth) * r;
    let seed = m.phase;
    m.anim(16, seed);
    // Dark limbal ring and a warm reflection below the pupil.
    patch(
        m,
        32,
        14,
        MATTE,
        |u, t| {
            let (s, c) = (u * TAU).sin_cos();
            let a = 1.78 * t;
            point(c * a.sin(), s * a.sin() * 1.094, a.cos() * 0.61)
        },
        |_, u, t| {
            let y = (TAU * u).sin() * (t * 1.78).sin();
            let amber = smooth(-0.39, -0.87, y) * smooth(0.86, 0.58, t);
            rgb(0x230f1b).mix(rgb(0xbe6030), amber)
        },
    );
    for (dx, dy, size) in [(-0.33, 0.405, 0.271), (0.325, 0.11, 0.113)] {
        m.ball(
            point(dx, dy, 0.551),
            r * size,
            rgb(0xfffcf2) * 1.24,
            LAMP,
            10,
        );
    }
    if rabbit {
        cord(m, 7, 0.018, COCOA, MATTE, |t| {
            point(side * (0.63 + 0.66 * t), 0.61 + t * t * 0.33, 0.08)
        });
    }
    m.anim(15, seed);
    if rabbit {
        oval(
            m,
            skin(side * 0.382, 2.58) + Z * 0.012,
            v(0.074, 0.028, 0.025),
            -0.15 * side,
            0xd5976d,
            PLUSH,
            10,
        );
    }
}

fn smile(m: &mut Mesh, rabbit: bool) {
    let snout = if rabbit { 0.82 } else { 1. };
    let center = v(0., 2.14, 0.796);
    let at = |x, y, z| center + v(x, y, z) * snout;
    if !rabbit {
        m.orb(center, v(0.322, 0.215, 0.108), rgb(CREAM), PLUSH, 26);
    }
    // A pair of rounded muzzle pads frame a small open smile.
    m.orb(
        at(0., -0.079, 0.109),
        v(0.108, 0.097, 0.024) * snout,
        rgb(0x541326),
        MATTE,
        20,
    );
    m.orb(
        at(0.008, -0.122, 0.124),
        v(0.067, 0.041, 0.017) * snout,
        rgb(0xff6065),
        PLUSH,
        16,
    );
    for side in SIDES {
        m.orb(
            at(0.102 * side, 0.011, 0.046),
            v(0.155, 0.109, 0.098) * snout,
            rgb(if rabbit { 0xfff4e3 } else { CREAM }),
            PLUSH,
            18,
        );
        cord(m, 13, 0.019 * snout, COCOA, MATTE, |t| {
            at(
                side * 0.158 * t,
                0.004 - 0.228 * t * (1. - t),
                0.149 - 0.012 * t,
            )
        });
    }
    let nose = if rabbit { 0xc33d4c } else { INK };
    m.orb(
        at(0., 0.065, 0.139),
        v(0.094, 0.064, 0.048) * snout,
        rgb(nose),
        SATIN,
        16,
    );
    m.orb(
        at(-0.024, 0.082, 0.18),
        v(0.026, 0.012, 0.009) * snout,
        rgb(PEARL),
        LAMP,
        9,
    );
}

// Puffy, nearly triangular ears with cream rolled edges. The central bowl
// flattens at the front, so the tips stay rounded even in silhouette.
fn ears(m: &mut Mesh, rabbit: bool) {
    for s in SIDES {
        if rabbit {
            m.anim(18, 1.);
            patch(
                m,
                36,
                30,
                PLUSH,
                |u, t| {
                    let (a, b) = (TAU * u).sin_cos();
                    let k = 0.5 - 0.5 * (PI * t).cos();
                    let r = (PI * t).sin().max(0.).powf(0.76);
                    let bend = if s < 0. { -0.18 } else { 0.017 };
                    v(
                        s * (0.365 + 0.36 * k + bend * k.powi(6)) + r * 0.251 * a,
                        2.845 + (1.39 + s * 0.072) * k,
                        -0.081 + 0.19 * k.powi(6) + r * 0.185 * b,
                    )
                },
                |_, u, t| {
                    let core = (TAU * u).cos() * (PI * t).sin().max(0.).powf(0.22);
                    let pink = rgb(0xff7283).mix(rgb(0xffb1a3), t);
                    rgb(CREAM).mix(pink, smooth(0.76, 0.85, core))
                },
            );
            m.anim(15, 1.);
        } else {
            patch(
                m,
                32,
                26,
                PLUSH,
                |u, t| {
                    let (a, b) = (TAU * u).sin_cos();
                    let k = 0.5 - 0.5 * (PI * t).cos();
                    let r = (PI * t).sin().max(0.) * (1.26 - 0.69 * k);
                    v(
                        s * (0.637 + 0.291 * k) + 0.395 * r * a,
                        2.608 + 0.91 * k,
                        -0.074 + 0.268 * r * b - 0.042 * b.max(0.).powi(6),
                    )
                },
                |_, u, t| {
                    let bowl = (TAU * u).cos() * (PI * t).sin().max(0.).powf(0.65);
                    let cream = rgb(GINGER).mix(rgb(CREAM), smooth(0.14, 0.36, bowl));
                    let brown = rgb(0x632125).mix(rgb(0xff9a7e), smooth(0.59, 0.93, bowl));
                    cream.mix(brown, smooth(0.45, 0.605, bowl))
                },
            );
        }
    }
}

fn cap(m: &mut Mesh) {
    // Six satin gores meet at a gilt button. Tilt the entire cap as one.
    let start = m.vertices.len();
    let at = |u: f32, t: f32| {
        let (s, c) = (TAU * u).sin_cos();
        let (a, b) = (1.57 * t).sin_cos();
        v(0.708 * b * s, 2.976 + 0.491 * a, 0.052 + 0.701 * b * c)
    };
    patch(m, 60, 15, SATIN, at, |_, u, _| {
        rgb(ROUGE).mix(rgb(VERMILION), (6. * PI * u).sin().abs().sqrt())
    });
    for i in 0..6 {
        cord(m, 14, 0.014, HONEY, GOLD, |t| at((i as f32 + 0.5) / 6., t));
    }
    let band = |u: f32, t: f32| {
        let (s, c) = (TAU * u).sin_cos();
        let f = 1. - 0.041 * t;
        v(0.748 * f * s, 2.918 + t * 0.161, 0.052 + 0.743 * f * c)
    };
    patch(m, 48, 3, SATIN, band, |_, _, _| rgb(0x262039));
    for t in [0., 1.] {
        cord(m, 48, 0.022, HONEY, GOLD, |u| band(u, t));
    }
    for i in -3..=3 {
        let p = band(i as f32 / 20., 0.5);
        m.ball(p, 0.033, rgb(THREAD), GOLD, 8);
    }
    let p = band(0., 0.5);
    m.orb(p, v(0.122, 0.121, 0.057), rgb(HONEY), GOLD, 18);
    m.orb(p + Z * 0.048, v(0.083, 0.083, 0.047), rgb(JADE), GLASS, 16);
    m.ball(p + v(-0.02, 0.034, 0.09), 0.016, rgb(PEARL), LAMP, 8);
    let tip = at(0., 1.);
    m.orb(tip, v(0.112, 0.054, 0.112), rgb(THREAD), GOLD, 16);
    m.ball(tip + Y * 0.079, 0.094, rgb(0xff3945), GLASS, 16);
    let tilt = |p: V| v(0.995 * p.x + 0.10 * p.y, 0.995 * p.y - 0.10 * p.x, p.z);
    for a in &mut m.vertices[start..] {
        a.p = tilt(a.p - Y * 2.94) + v(0.062, 2.94, 0.);
        a.n = tilt(a.n);
    }
}

fn blossom(m: &mut Mesh, p: V, size: f32, color: u32) {
    for i in 0..5 {
        let a = 2. * PI * i as f32 / 5. + 0.35;
        let out = face(a);
        oval(
            m,
            p + out * (0.54 * size),
            v(0.507, 0.39, 0.234) * size,
            a,
            color,
            SATIN,
            12,
        );
        let tip = p + (out * 0.36 + Z * 0.279) * size;
        m.rod(p + Z * (0.248 * size), tip, 0.041 * size, rgb(THREAD), GOLD);
        m.ball(tip, size * 0.085, rgb(PEARL), LAMP, 7);
    }
    m.ball(p + Z * (0.251 * size), size * 0.207, rgb(HONEY), GOLD, 12);
}

fn hairpin(m: &mut Mesh) {
    let root = v(0.666, 2.985, 0.458);
    for (x, y) in [(0.287, 0.146), (0.376, 0.054), (-0.142, 0.225)] {
        let p = root + v(x, y, -0.036);
        m.rod(root - X * 0.18, p, 0.019, rgb(THREAD), GOLD);
        m.ball(p, 0.047, rgb(PEARL), GLASS, 10);
    }
    oval(
        m,
        root + v(0.039, 0.212, 0.),
        v(0.165, 0.063, 0.059),
        1.18,
        JADE,
        SATIN,
        14,
    );
    oval(
        m,
        root + v(-0.191, -0.052, 0.),
        v(0.152, 0.071, 0.047),
        0.25,
        TEAL,
        SATIN,
        14,
    );
    blossom(m, root + v(-0.173, 0.127, 0.007), 0.135, 0xff8b86);
    blossom(m, root + v(0.211, -0.117, 0.012), 0.146, 0xff8c44);
    blossom(m, root + Z * 0.039, 0.221, 0xf31046);
    for j in 0..2 {
        let p = root + v(0.249 + 0.083 * j as f32, -0.131, 0.);
        let end = p + v(0.056, -0.276 - 0.118 * j as f32, -0.041);
        m.rod(p, end, 0.012, rgb(HONEY), GOLD);
        for i in 1..=3 {
            m.ball(p.mix(end, i as f32 * 0.237), 0.026, rgb(PEARL), PLUSH, 8);
        }
        oval(m, end, v(0.043, 0.082, 0.043), 0., JADE, GLASS, 10);
    }
}

// The tunic and its applied trim use the same cut, keeping the knot ends
// and scrollwork on the surface as the garment flares out near the hem.
fn cut(y: f32) -> V {
    let t = (y - 0.382) / 1.19;
    let belly = (PI * t).sin();
    let shoulder = t.powi(8);
    v(
        0.726 - 0.183 * t + 0.066 * belly - 0.107 * shoulder,
        y,
        0.562 - 0.174 * t + 0.107 * belly - 0.027 * shoulder,
    )
}

fn tunic(x: f32, y: f32) -> V {
    let r = cut(y);
    v(x, y, r.z * (1. - (x / r.x).powi(2)).max(0.).sqrt())
}

fn knot(m: &mut Mesh, y: f32, accent: u32) {
    // Paired silk loops and a raised, spherical knot button.
    for s in SIDES {
        let loop_at = |t: f32| {
            let (a, b) = (TAU * t).sin_cos();
            tunic(s * (0.136 - 0.099 * b), y + 0.044 * a * (1. - 0.33 * b))
        };
        cord(m, 20, 0.029, accent, SATIN, |t| loop_at(t) + Z * 0.013);
        cord(m, 20, 0.018, THREAD, GOLD, |t| loop_at(t) + Z * 0.039);
        m.ball(tunic(s * 0.246, y) + Z * 0.031, 0.029, rgb(HONEY), GOLD, 8);
    }
    let p = tunic(0., y) + Z * 0.062;
    m.ball(p, 0.066, rgb(THREAD), GOLD, 14);
    m.ball(p + Z * 0.052, 0.032, rgb(accent), GLASS, 9);
}

fn jacket(m: &mut Mesh, rabbit: bool) {
    let (base, edge) = if rabbit {
        (JADE, TEAL)
    } else {
        (VERMILION, ROUGE)
    };
    let cross = |u: f32, y: f32| {
        let r = cut(y);
        let (s, c) = (TAU * u).sin_cos();
        v(r.x * s, y, r.z * c)
    };
    patch(
        m,
        64,
        24,
        SATIN,
        |u, t| cross(u, 0.382 + 1.19 * t),
        |p, u, t| {
            let folds = (TAU * u * 14.).cos() * (1. - t);
            let shadow = smooth(0.32, 0.58, p.x.abs()) * 0.18 + 0.28 * smooth(0.56, 0.88, t);
            rgb(base) * (1. - shadow + folds * 0.045)
        },
    );
    patch(
        m,
        64,
        3,
        SATIN,
        |u, t| {
            let p = cross(u, 0.362 + 0.114 * t);
            v(p.x * 1.021, p.y, p.z * 1.021)
        },
        |_, _, _| rgb(edge),
    );
    for y in [0.372, 0.476] {
        cord(m, 54, 0.024, THREAD, GOLD, |u| {
            let p = cross(u, y);
            v(p.x * 1.022, p.y, p.z * 1.022)
        });
    }
    for i in -5..=5 {
        let a = i as f32 / 22.;
        let p = cross(a, 0.422);
        m.ball(
            p + polar(PI * 0.5 - a * TAU) * 0.016,
            0.019,
            rgb(THREAD),
            GOLD,
            7,
        );
    }
    cord(m, 24, 0.044, edge, SATIN, |t| tunic(0., 0.404 + t * 1.025));
    cord(m, 24, 0.014, THREAD, GOLD, |t| {
        tunic(0., 0.404 + t * 1.025) + Z * 0.039
    });
    for y in [0.658, 0.911, 1.164] {
        knot(m, y, if rabbit { ROUGE } else { TEAL });
    }
    for s in SIDES {
        for i in 0..2 {
            let x = 0.391 + 0.131 * i as f32;
            let y = 0.656 - 0.047 * i as f32;
            cord(m, 24, 0.014, HONEY, GOLD, |t| {
                let a = t * 7.8;
                let r = 0.017 + 0.107 * t;
                tunic(s * (x - r * a.cos()), y - r * a.sin()) + Z * 0.014
            });
        }
        // Upright mandarin collar. Round the front tips down to meet
        // the center fastening and add two contrasting welt seams.
        let collar = |u: f32, t: f32| {
            let a = PI * u + 0.048 + 0.111 * t.powi(3);
            v(
                s * (0.565 - 0.074 * t) * a.sin(),
                1.302 + t * 0.237 + 0.08 * a.sin() - 0.054 * (-19. * u).exp(),
                (0.527 - 0.039 * t) * a.cos(),
            )
        };
        patch(m, 34, 6, SATIN, collar, |_, _, _| rgb(edge));
        for h in [0., 1.] {
            cord(m, 34, 0.024, THREAD, GOLD, |t| collar(t, h));
        }
        cord(m, 8, 0.024, THREAD, GOLD, |t| collar(0., t));
    }
    m.orb(
        v(0., 1.363, 0.519),
        v(0.085, 0.086, 0.046),
        rgb(HONEY),
        GOLD,
        14,
    );
    m.ball(
        v(0., 1.363, 0.563),
        0.052,
        rgb(if rabbit { ROUGE } else { JADE }),
        GLASS,
        12,
    );
}

fn boots(m: &mut Mesh, rabbit: bool) {
    for s in SIDES {
        let p = v(0.331 * s, 0.189, 0.119);
        let body = if rabbit { ROUGE } else { 0x292339 };
        m.orb(
            p + v(0., 0.165, -0.13),
            v(0.248, 0.302, 0.272),
            rgb(INK),
            PLUSH,
            16,
        );
        m.orb(p, v(0.308, 0.177, 0.438), rgb(body), SATIN, 24);
        m.orb(
            p - Y * 0.113,
            v(0.311, 0.074, 0.443),
            rgb(0x451c28),
            SATIN,
            20,
        );
        cord(m, 26, 0.026, THREAD, GOLD, |t| {
            p + polar(t * TAU).scale(v(0.302, 0., 0.439)) - Y * 0.072
        });
        cord(m, 20, 0.013, HONEY, GOLD, |t| {
            let a = (t - 0.5) * 2.3;
            let h = 0.36 + 0.16 * (7.3 * a).cos();
            let k = (1. - h * h).sqrt();
            p + v(0.308 * a.sin() * k, h * 0.177, 0.439 * a.cos() * k)
        });
        m.ball(p + v(0., 0.047, 0.418), 0.037, rgb(PEARL), GOLD, 9);
    }
}

// A flared lip curls up around the central dome of the sycee.
fn ingot(m: &mut Mesh, p: V) {
    let cup = |u: f32, h: f32| {
        let (s, c) = (u * TAU).sin_cos();
        let width = 0.197 + 0.215 * h.powi(2) + 0.029 * (PI * h).sin();
        p + v(
            s * width,
            0.137 * h + 0.182 * s * s * h * h,
            c * (0.142 + 0.063 * h),
        )
    };
    patch(m, 40, 10, GOLD, cup, |_, _, t| {
        rgb(0xffad21).mix(rgb(THREAD), t)
    });
    patch(
        m,
        40,
        6,
        GOLD,
        |u, t| cup(u, 1.).mix(p + Y * 0.024, t),
        |_, _, _| rgb(0xda6d0c),
    );
    cord(m, 40, 0.029, THREAD, GOLD, |u| cup(u, 1.));
    cord(m, 32, 0.026, HONEY, GOLD, |u| cup(u, 0.));
    m.orb(p + Y * 0.134, v(0.221, 0.193, 0.173), rgb(HONEY), GOLD, 28);
    m.orb(
        p + v(-0.083, 0.249, 0.124),
        v(0.048, 0.022, 0.016),
        rgb(PEARL),
        LAMP,
        10,
    );
}

fn envelope(m: &mut Mesh, p: V) {
    let right = face(0.249);
    let up = Z.cross(right);
    let at = |x: f32, y: f32| p + right * x + up * y;
    let (a, b) = (right * 0.194, up * 0.283);
    m.panel(p, a, b, rgb(ROUGE), SATIN);
    m.panel(p + Z * 0.007, a * 0.936, b * 0.947, rgb(VERMILION), SATIN);
    for s in SIDES {
        m.rod(p + a * s - b, p + a * s + b, 0.012, rgb(THREAD), GOLD);
        m.rod(p - a + b * s, p + a + b * s, 0.012, rgb(THREAD), GOLD);
    }
    cord(m, 16, 0.013, THREAD, GOLD, |t| {
        at(0.383 * (t - 0.5), 0.124 + 0.336 * (t - 0.5).powi(2)) + Z * 0.011
    });
    let coin = at(0., 0.029) + Z * 0.026;
    m.orb(coin, v(0.119, 0.119, 0.026), rgb(HONEY), GOLD, 20);
    m.panel(
        coin + Z * 0.027,
        right * 0.044,
        up * 0.044,
        rgb(ROUGE),
        SATIN,
    );
    m.ring(
        coin + Z * 0.016,
        right * 0.101,
        up * 0.101,
        0.008,
        rgb(THREAD),
        GOLD,
        20,
    );
}

fn greeting(m: &mut Mesh, p: V) {
    m.orb(p, v(0.196, 0.225, 0.177), rgb(CREAM), PLUSH, 20);
    for j in -1..=1 {
        let t = j as f32;
        let toe = p + v(t * 0.118, 0.164 - 0.037 * t.abs(), 0.024);
        m.orb(toe, v(0.086, 0.116, 0.107), rgb(CREAM), PLUSH, 14);
        m.orb(
            toe + Z * 0.104,
            v(0.039, 0.05, 0.025),
            rgb(0xff9292),
            PLUSH,
            10,
        );
    }
    m.orb(
        p + v(0., -0.017, 0.165),
        v(0.093, 0.073, 0.026),
        rgb(0xff858c),
        PLUSH,
        16,
    );
    m.orb(
        p + v(-0.166, 0.011, 0.062),
        v(0.093, 0.108, 0.095),
        rgb(CREAM),
        PLUSH,
        12,
    );
}

fn sleeve(m: &mut Mesh, rabbit: bool, outer: bool) {
    let seed = m.phase;
    let s = if outer { seed } else { -seed };
    if outer {
        m.anim(17, seed);
    }
    let (fabric, cuff) = if rabbit {
        (JADE, TEAL)
    } else {
        (VERMILION, ROUGE)
    };
    let shoulder = v(s * 0.368, 1.27, 0.);
    let (elbow, wrist) = match (rabbit, outer) {
        (true, true) => (v(0.973, 0.763, 0.197), v(1.009, 1.229, 0.536)),
        (false, true) => (v(-0.926, 0.629, 0.241), v(-0.823, 0.857, 0.661)),
        _ => (v(s * 0.931, 1.054, 0.091), v(s * 0.606, 0.941, 0.547)),
    };
    let at = |t: f32| shoulder.mix(elbow, t).mix(elbow.mix(wrist, t), t);
    let r = |t: f32| 0.234 + 0.055 * (PI * t).sin() + 0.038 * t;
    sweep(m, 20, 24, SATIN, at, r, |t, u| {
        let ripples = 0.063 * (u * TAU * 8. + t * 0.7).cos();
        rgb(fabric) * (0.75 + 0.29 * t + ripples)
    });
    let axis = (wrist - elbow).unit();
    let right = axis.cross(Y).unit();
    let up = axis.cross(right);
    let band = |t: f32| wrist + axis * (0.178 * t - 0.134);
    m.frustum(band(0.), band(1.), 0.309, 0.297, rgb(cuff), SATIN, 26);
    for t in [0., 1.] {
        cord(m, 28, 0.021, THREAD, GOLD, |u| {
            let (s, c) = (u * TAU).sin_cos();
            band(t) + (right * s + up * c) * (0.308 - 0.011 * t)
        });
    }
    for i in 0..12 {
        let (s, c) = (i as f32 * TAU / 12.).sin_cos();
        let radial = right * s + up * c;
        m.ball(band(0.5) + radial * 0.302, 0.026, rgb(THREAD), GOLD, 8);
    }
    m.frustum(band(1.), band(1.2), 0.295, 0.002, rgb(INK), SATIN, 26);
    if rabbit && outer {
        greeting(m, wrist + v(0.012, 0.167, 0.119));
    } else {
        let p = wrist + axis * 0.126 + Z * 0.037;
        let fur = if rabbit { CREAM } else { COCOA };
        m.orb(p, v(0.225, 0.211, 0.196), rgb(fur), PLUSH, 18);
        if rabbit {
            envelope(m, p + v(0.045, 0.102, 0.159));
            m.orb(
                p + v(-0.114, -0.046, 0.184),
                v(0.109, 0.086, 0.071),
                rgb(fur),
                PLUSH,
                16,
            );
        } else {
            for j in -1..=1 {
                let t = j as f32;
                let y = if outer { 0.054 } else { -0.028 };
                let q = p + v(0.113 * t, y - 0.023 * t.abs(), 0.132);
                m.orb(q, v(0.094, 0.099, 0.091), rgb(0x672e28), PLUSH, 12);
            }
            if outer {
                ingot(m, p + v(0.024, 0.111, 0.061));
            }
        }
    }
    m.anim(15, seed);
}

fn tail(m: &mut Mesh) {
    let path = |t: f32| {
        v(
            -0.309 - 0.752 * (t * 1.76).sin(),
            0.454 - 0.175 * (t * PI).sin() + 0.684 * t * t,
            -0.187 - 0.13 * t,
        )
    };
    let radius = |t: f32| 0.134 + 0.135 * (t * 2.41).sin();
    let band = |t: f32| {
        rgb(if (t * 6.) as i32 % 2 == 0 {
            GINGER
        } else {
            0x9f3927
        })
    };
    sweep(m, 54, 18, PLUSH, path, radius, |t, _| band(t));
    m.ball(path(1.), radius(1.), rgb(CREAM), PLUSH, 18);
}

pub fn model(m: &mut Mesh) {
    for side in SIDES {
        let first = m.vertices.len();
        m.anim(15, side);
        let rabbit = side > 0.;
        boots(m, rabbit);
        jacket(m, rabbit);
        sleeve(m, rabbit, false);
        sleeve(m, rabbit, true);
        head(m, rabbit);
        ears(m, rabbit);
        if rabbit {
            hairpin(m);
            m.ball(v(-0.704, 0.655, -0.302), 0.225, rgb(CREAM), PLUSH, 16);
        } else {
            cap(m);
            tail(m);
        }
        let origin = v(1.21 * side, -3.28, 1.);
        for a in &mut m.vertices[first..] {
            a.p = a.p + origin;
        }
    }
    m.anim(0, 0.);
}
