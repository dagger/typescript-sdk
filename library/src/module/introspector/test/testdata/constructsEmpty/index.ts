import { func, object } from "../../../../decorators.js"

class Base {
  greeting = "hi"
}

function tagged<T>(constructor: T): T {
  return constructor
}

@object()
export class Initialized {
  @func()
  greeting = "hi"
}

@object()
export class Derived extends Base {
  @func()
  hello(): string {
    return this.greeting
  }
}

@tagged
@object()
export class Decorated {
  @func()
  hello(): string {
    return "hi"
  }
}

@object()
export class Constructed {
  constructor() {}

  @func()
  hello(): string {
    return "hi"
  }
}

@object()
export class ConstructsEmpty {
  @func()
  initialized(): Initialized {
    return new Initialized()
  }

  @func()
  derived(): Derived {
    return new Derived()
  }

  @func()
  decorated(): Decorated {
    return new Decorated()
  }

  @func()
  constructed(): Constructed {
    return new Constructed()
  }
}
