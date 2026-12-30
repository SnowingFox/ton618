# Fonts of the website

Cut from `packages/ui/assets/fonts` (Inter and Geist Mono, SIL Open Font License 1.1) to Latin letters and the weights 400 to 600.
A new character on the landing pages, for example another arrow, has to be in the list here and in `unicode-range` in
`app/(landing)/layout.tsx`. With `pip install fonttools brotli`, from the repository's root:

```sh
U='U+0020-007E,U+00A0-017F,U+2010-2015,U+2018-201F,U+2020-2022,U+2026,U+2030,U+2032-2033,U+2039-203A,U+20AC,U+2122,U+2190-2193,U+2196-2199,U+2212,U+2318'
for f in InterVariable GeistMono-Variable; do
  fonttools varLib.instancer packages/ui/assets/fonts/$f.woff2 wght=400:600 -o /tmp/$f.ttf
  pyftsubset /tmp/$f.ttf --unicodes="$U" --layout-features='ccmp,locl,kern,mark,mkmk,calt,liga,tnum,case,cv02,cv03,cv04,cv11' \
    --flavor=woff2 --output-file=apps/site/fonts/$f-latin.woff2
done
```
