project = "mesa3d.org"
why     = "mesa.freedesktop.org/archive redirects https to plain http, which zpkb refuses since v0.155.0; archive.mesa3d.org serves the archives without leaving https. Unnecessary once the recipe itself names archive.mesa3d.org."

edits = [
  {
    path = "distributable.url"
    set  = "https://archive.mesa3d.org/mesa-{{version}}.tar.xz"
  },
  {
    path = "versions.url"
    set  = "https://archive.mesa3d.org/"
  },
]
