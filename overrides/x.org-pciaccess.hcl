project = "x.org/pciaccess"
why     = "www.x.org/pub/ redirects https to plain http, which zpkb refuses since v0.155.0; /archive/ serves the same files without leaving https. Unnecessary once the recipe itself names /archive/."

edits = [
  {
    path = "distributable.url"
    set  = "https://www.x.org/archive/individual/lib/libpciaccess-{{version.marketing}}.tar.gz"
  },
  {
    path = "versions.url"
    set  = "https://www.x.org/archive/individual/lib/"
  },
]
