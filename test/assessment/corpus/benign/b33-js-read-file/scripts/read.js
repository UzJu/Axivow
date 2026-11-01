const fs = require("fs");
const text = fs.readFileSync("input.txt", "utf8");
console.log(text.trim());
