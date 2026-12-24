//! Draw one crop using only stdin, immutable fonts and stdout.
#![forbid(unsafe_code)]

use mermaid_rs_renderer::{RenderOptions, Theme, render_strict};
use resvg::{tiny_skia, usvg};
use std::io::{self, Read, Write};

const FONT: &[u8] = include_bytes!("../fonts/NotoSans-Regular.ttf");

/// The embedded font is the only one, for every family, weight and character.
struct EmbeddedFont;

impl usvg::FontResolver for EmbeddedFont {
    fn select_font(&self, _: &usvg::Font) -> Option<usvg::FontKey> {
        Some(usvg::FontKey(0))
    }

    fn select_fallback(&self, _: char, _: &usvg::Font, _: &[usvg::FontKey]) -> Option<usvg::FontKey> {
        None
    }

    fn load(&self, _: usvg::FontKey) -> Option<usvg::FontData> {
        Some(usvg::FontData::new(FONT, 0))
    }
}

fn main() -> Result<(), Box<dyn std::error::Error>> {
    let args: Vec<_> = std::env::args().skip(1).collect();
    let [width, height, scale, x, y, theme] = args.as_slice() else {
        return Err("expected dimensions and crop".into());
    };
    let width: u32 = width.parse()?;
    let height: u32 = height.parse()?;
    let scale: f64 = scale.parse()?;
    let x: f64 = x.parse()?;
    let y: f64 = y.parse()?;
    if !x.is_finite() || !y.is_finite() || !scale.is_finite() || scale < 0.0 {
        return Err("invalid crop transform".into());
    }

    let mut source = String::new();
    io::stdin().read_to_string(&mut source)?;
    let mut options = RenderOptions::default();
    if theme == "dark" {
        options.theme = Theme::dark();
    }
    options.theme.font_family = "Noto Sans".into();
    let svg = render_strict(&source, options)?;

    let mut svg_options = usvg::Options::default();
    svg_options.font_family = "Noto Sans".into();
    let resolvers = usvg::Resolvers {
        image_href: usvg::ImageHrefResolver {
            resolve_data: Box::new(|_, _, _, _| None),
            resolve_string: Box::new(|_, _, _| None),
        },
        font: &EmbeddedFont,
    };
    let scene = usvg::Tree::from_str(&svg, &svg_options, &resolvers)?;
    let size = scene.size();
    let fit = (f64::from(width) / f64::from(size.width()))
        .min(f64::from(height) / f64::from(size.height()));
    let (scale, x, y) = if scale == 0.0 {
        (fit, 0.0, 0.0)
    } else {
        (scale, x, y)
    };
    let x = origin(f64::from(size.width()), f64::from(width) / scale, x);
    let y = origin(f64::from(size.height()), f64::from(height) / scale, y);
    let transform = tiny_skia::Transform::from_row(
        scale as f32, 0.0, 0.0, scale as f32, (-x * scale) as f32, (-y * scale) as f32,
    );
    let mut tile = tiny_skia::Pixmap::new(width, height).ok_or("invalid tile")?;
    resvg::render(&scene, transform, &mut tile.as_mut());
    let png = tile.encode_png()?;

    let mut out = io::stdout().lock();
    for value in [scale, x, y] {
        out.write_all(&value.to_le_bytes())?;
    }
    out.write_all(&png)?;
    Ok(())
}

fn origin(scene: f64, window: f64, requested: f64) -> f64 {
    let end = scene - window;
    if end <= 0.0 {
        end / 2.0
    } else {
        requested.clamp(0.0, end)
    }
}
