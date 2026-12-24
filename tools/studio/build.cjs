const esbuild = require('esbuild')
esbuild.buildSync({entryPoints:['app.js'],bundle:true,nodePaths:require("module").globalPaths,platform:'browser',minify:true,
 alias:{'@automerge/automerge':require('path').resolve(require.resolve('@automerge/automerge'),'../../mjs/entrypoints/fullfat_base64.js')},outfile:'../../internal/studio/ui/app.js',legalComments:'eof'})
