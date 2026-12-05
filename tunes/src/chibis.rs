// Poses des compagnons intégrées à l'appli (WebP 500 px). Un PNG du même nom dans le dossier « chibis » passe avant.

pub static POSES: &[(&str, &[u8])] = &[
    ("tunes-beatrix-01", include_bytes!("../assets/chibis/tunes-beatrix-01.webp") as &[u8]),
    ("tunes-beatrix-02", include_bytes!("../assets/chibis/tunes-beatrix-02.webp") as &[u8]),
    ("tunes-beatrix-03", include_bytes!("../assets/chibis/tunes-beatrix-03.webp") as &[u8]),
    ("tunes-beatrix-04", include_bytes!("../assets/chibis/tunes-beatrix-04.webp") as &[u8]),
    ("tunes-beatrix-05", include_bytes!("../assets/chibis/tunes-beatrix-05.webp") as &[u8]),
    ("tunes-beatrix-06", include_bytes!("../assets/chibis/tunes-beatrix-06.webp") as &[u8]),
    ("tunes-beatrix-07", include_bytes!("../assets/chibis/tunes-beatrix-07.webp") as &[u8]),
    ("tunes-beatrix-08", include_bytes!("../assets/chibis/tunes-beatrix-08.webp") as &[u8]),
    ("tunes-beatrix-09", include_bytes!("../assets/chibis/tunes-beatrix-09.webp") as &[u8]),
    ("tunes-beatrix-10", include_bytes!("../assets/chibis/tunes-beatrix-10.webp") as &[u8]),
    ("tunes-beatrix-11", include_bytes!("../assets/chibis/tunes-beatrix-11.webp") as &[u8]),
    ("tunes-beatrix-12", include_bytes!("../assets/chibis/tunes-beatrix-12.webp") as &[u8]),
    ("tunes-duo-01", include_bytes!("../assets/chibis/tunes-duo-01.webp") as &[u8]),
    ("tunes-duo-02", include_bytes!("../assets/chibis/tunes-duo-02.webp") as &[u8]),
    ("tunes-duo-03", include_bytes!("../assets/chibis/tunes-duo-03.webp") as &[u8]),
    ("tunes-duo-04", include_bytes!("../assets/chibis/tunes-duo-04.webp") as &[u8]),
    ("tunes-duo-05", include_bytes!("../assets/chibis/tunes-duo-05.webp") as &[u8]),
    ("tunes-kasumi-01", include_bytes!("../assets/chibis/tunes-kasumi-01.webp") as &[u8]),
    ("tunes-kasumi-02", include_bytes!("../assets/chibis/tunes-kasumi-02.webp") as &[u8]),
    ("tunes-kasumi-03", include_bytes!("../assets/chibis/tunes-kasumi-03.webp") as &[u8]),
    ("tunes-kasumi-04", include_bytes!("../assets/chibis/tunes-kasumi-04.webp") as &[u8]),
    ("tunes-kasumi-05", include_bytes!("../assets/chibis/tunes-kasumi-05.webp") as &[u8]),
    ("tunes-kasumi-06", include_bytes!("../assets/chibis/tunes-kasumi-06.webp") as &[u8]),
    ("tunes-kasumi-07", include_bytes!("../assets/chibis/tunes-kasumi-07.webp") as &[u8]),
    ("tunes-kasumi-08", include_bytes!("../assets/chibis/tunes-kasumi-08.webp") as &[u8]),
    ("tunes-kasumi-09", include_bytes!("../assets/chibis/tunes-kasumi-09.webp") as &[u8]),
    ("tunes-kasumi-10", include_bytes!("../assets/chibis/tunes-kasumi-10.webp") as &[u8]),
    ("tunes-kasumi-11", include_bytes!("../assets/chibis/tunes-kasumi-11.webp") as &[u8]),
    ("tunes-kasumi-12", include_bytes!("../assets/chibis/tunes-kasumi-12.webp") as &[u8]),
];

pub fn get(name: &str) -> Option<&'static [u8]> {
    POSES.iter().find(|(n, _)| *n == name).map(|(_, b)| *b)
}
