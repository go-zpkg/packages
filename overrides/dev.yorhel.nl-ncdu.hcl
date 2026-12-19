project = "dev.yorhel.nl/ncdu"
why     = "dev.yorhel.nl/download/ redirects https to plain http to drop the trailing slash, which zpkb refuses since v0.155.0; without the slash the page answers over https. Unnecessary once the recipe itself drops it."

edits = [
  {
    path = "versions.url"
    set  = "https://dev.yorhel.nl/download"
  },
]
