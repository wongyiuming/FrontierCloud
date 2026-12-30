//! Hand-drawn gold leaf lettering. Each hex pair is one point on a 16 x 16
//! brush grid. Spaces lift the brush. No font or canvas readback is needed.
use super::*;

fn strokes(c: char) -> &'static str {
    match c {
        '一' => "0877f6",
        '帆' => "141b 14646b5a 32464f 817a6e 81c1caddfe f9ed 9698a9",
        '风' => "21290e 21c1c8ddfe f9eb 4499ab a3886a4c",
        '顺' => "121a0e 424c 626d 81f0 b1a4 848b 84e3eb b6b99d7f cbfe",
        '年' => "4106 32d2 36c5 363a 0af9 828f",
        '好' => "40196c 0685 656a3d0f 82e1b6 b6caccaf9d 78f7",
        '万' => "1262f1 61673c0e 56d5bc9f7d",
        '事' => "11e1 707f5d 3335 33c3c5 35c5 27d7db 09f9 2bdb",
        '如' => "40196c 0685 65693d0f 848d 84e3dc 8cdc",
        '意' => "7181 23c2 4446 a4a5 06e5 383b 38c7cb 39c9 3bcb 2c0f 5c5e7fbece 7c9e ccfe",
        '步' => "7076 73c2 3336 06f5 787b6c5b 480b a8db c99c6e1f",
        '高' => "7081 12f2 3436 34c3c6 36c6 181f 18e7eecd 5a5d 5aaaad 5dad",
        '新' => "3042 1382 2436 6366 0685 0988 464f 290c 698b 93f0 9299796f 96f5 c6cf",
        '春' => "32d1 24c4 16f6 8075440a a6c9fb 393e 39b9be 3cbc 3ebe",
        '大' => "16e5 80764b0f 8699bcfe",
        '吉' => "7076 13e2 36c6 393e 39c8ce 3ece",
        _ => unreachable!(),
    }
}

fn letter(m: &mut Mesh, c: char, center: V, size: f32) {
    let unit = size / 16.;
    for stroke in strokes(c).split_ascii_whitespace() {
        let mut points = stroke.as_bytes().chunks_exact(2).map(|a| {
            let grid = |i: u8| (i as char).to_digit(16).unwrap() as f32;
            let x = grid(a[0]) - 7.5;
            let y = 7.5 - grid(a[1]);
            center + v(x + y * 0.052, y + x * 0.023, 0.) * unit
        });
        let mut a = points.next().unwrap();
        for b in points {
            let d = (b - a).unit();
            let n = v(-d.y, d.x, 0.) * unit;
            let r = if d.y.abs() > 0.6 { 0.87 } else { 0.72 };
            // The broad start and turned tip resemble a loaded brush.
            let q = a - d * (0.51 * unit);
            let e = b + d * (0.42 * unit);
            m.quad(
                q - n * (r * 0.69),
                e - n * r,
                e + n * r - d * (unit * 0.47),
                q + n * (r * 0.87) + d * (unit * 0.4),
                rgb(0xffdf83) * 1.22,
                14.,
            );
            a = b;
        }
    }
}

pub fn model(m: &mut Mesh) {
    m.anim(0, 0.);
    for (text, x) in [("一帆风顺年年好", 3.36), ("万事如意步步高", -3.36)] {
        for (i, c) in text.chars().enumerate() {
            letter(m, c, v(x, -0.65 + (3. - i as f32) * 0.526, -1.075), 0.47);
        }
    }
    for (i, c) in "新春大吉".chars().enumerate() {
        letter(m, c, v((i as f32 - 1.5) * 0.70, 1.74, -0.895), 0.61);
    }
}
