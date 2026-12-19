project = "x.org/font-util"
why     = "www.x.org/releases/ redirects https to plain http, which zpkb refuses since v0.155.0; /archive/ serves the same files without leaving https. Unnecessary once the recipe itself names /archive/."

edits = [
  {
    path = "distributable.url"
    set  = "https://www.x.org/archive/individual/font/font-util-{{version}}.tar.xz"
  },
  {
    path = "versions.url"
    set  = "https://www.x.org/archive/individual/font/"
  },
]
