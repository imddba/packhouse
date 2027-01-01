const greet = require("@packhouse-e2e/greeter");
const isNumber = require("is-number");
if (!isNumber(42)) {
  throw new Error("is-number did not load");
}
console.log(greet("npm"));
