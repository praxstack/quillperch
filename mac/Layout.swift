import AppKit
import WebKit

enum DeskLayout: String, CaseIterable {
  case kindle, wide
  var title: String { self == .kindle ? "Kindle Layout" : "Wide Layout" }
  var minimum: NSSize {
    self == .kindle ? NSSize(width: 240, height: 240) : NSSize(width: 600, height: 550)
  }
}

enum DeskRotation: String, CaseIterable {
  case portrait, left, right
  var title: String { "Rotation: " + rawValue.capitalized }
  var arrow: Int {
    switch self {
    case .portrait: return NSUpArrowFunctionKey
    case .left: return NSLeftArrowFunctionKey
    case .right: return NSRightArrowFunctionKey
    }
  }
}

enum DeskView: String, CaseIterable {
  case desk, simple, clock, analogue, wallpaper, photo, now
  var title: String { rawValue.capitalized }
}

// These choices belong to this Mac. They never enter the desk, so they do not
// sync or appear in a backup. A smoke test passes no store and leaves no trace.
final class LookChoice {
  private let saved: UserDefaults?
  let firstRun: Bool
  var sizes: [DeskLayout: NSSize] = [:]
  var layout: DeskLayout { didSet { remember() } }
  // Whether the saved window belongs to a turned device.
  var turned: Bool { didSet { remember() } }
  // The layout to return to. While this is set, a quit forgets the small window.
  private(set) var pinned: DeskLayout?
  var upright: Bool { didSet { saved?.set(upright, forKey: "DeskUpright") } }

  init(saved: UserDefaults?) {
    self.saved = saved
    let name = saved?.string(forKey: "DeskLayout")
    firstRun = name == nil
    layout = DeskLayout(rawValue: name ?? "") ?? .kindle
    turned = saved?.bool(forKey: "DeskTurned") ?? false
    upright = saved?.object(forKey: "DeskUpright") as? Bool ?? true
    for layout in DeskLayout.allCases {
      if let text = saved?.string(forKey: "DeskSize." + layout.rawValue) {
        let size = NSSizeFromString(text)
        if size.width >= layout.minimum.width, size.height >= layout.minimum.height {
          sizes[layout] = size
        }
      }
    }
  }

  // AppKit saves the window under this name. An empty name saves nothing.
  var frameName: String { saved == nil || pinned != nil ? "" : "PixelDeskWindow" }

  private func remember() {
    guard pinned == nil else { return }
    saved?.set(layout.rawValue, forKey: "DeskLayout")
    saved?.set(turned, forKey: "DeskTurned")
  }

  func pin() { if pinned == nil { pinned = layout } }

  func unpin() -> DeskLayout {
    defer { pinned = nil }
    return pinned ?? layout
  }

  func size(for layout: DeskLayout) -> NSSize {
    sizes[layout]
      ?? (layout == .kindle ? NSSize(width: 668, height: 904) : NSSize(width: 1040, height: 720))
  }

  func keep(_ size: NSSize, for layout: DeskLayout) {
    sizes[layout] = size
    saved?.set(NSStringFromSize(size), forKey: "DeskSize." + layout.rawValue)
  }

  // The web view does not report these macOS choices to the page itself.
  static var solid: Bool { NSWorkspace.shared.accessibilityDisplayShouldReduceTransparency }
  static var contrast: Bool { NSWorkspace.shared.accessibilityDisplayShouldIncreaseContrast }

  var script: String {
    "window.deskLayout='\(layout.rawValue)';window.deskUpright=\(upright);window.deskSolid=\(Self.solid);window.deskContrast=\(Self.contrast);"
  }
}

// Holds the page. In the Kindle layout the page always measures 600 by 800
// points, or 800 by 600 when the device is turned. Page zoom scales it to the
// window, so WebKit draws the text again at full resolution.
final class DeviceStage: NSView {
  static let screen = NSSize(width: 600, height: 800)
  static let edge: CGFloat = 34
  static let chin: CGFloat = 70
  let web: WKWebView
  var layout = DeskLayout.kindle { didSet { arrange() } }
  var rotation = DeskRotation.portrait { didSet { arrange() } }
  var upright = true { didSet { arrange() } }
  private var device = NSRect.zero
  private(set) var scale: CGFloat = 1

  init(web: WKWebView, frame: NSRect) {
    self.web = web
    super.init(frame: frame)
    addSubview(web)
    arrange()
  }
  required init?(coder: NSCoder) { nil }

  override var isFlipped: Bool { true }
  override var isOpaque: Bool { true }
  var turned: Bool { layout == .kindle && upright && rotation != .portrait }

  override func setFrameSize(_ size: NSSize) {
    super.setFrameSize(size)
    arrange()
  }
  override func viewDidChangeBackingProperties() {
    super.viewDidChangeBackingProperties()
    arrange()
  }

  // The reader is held upright, so its lower edge follows the quarter turn.
  // The page turns left on the reader, and the person turns the reader right.
  private func arrange() {
    needsDisplay = true
    guard layout == .kindle else {
      scale = 1
      web.pageZoom = 1
      web.frame = bounds
      return
    }
    let edge = Self.edge, chin = Self.chin
    let page = turned ? NSSize(width: Self.screen.height, height: Self.screen.width) : Self.screen
    let whole = turned
      ? NSSize(width: page.width + edge + chin, height: page.height + 2 * edge)
      : NSSize(width: page.width + 2 * edge, height: page.height + edge + chin)
    let fit = min(bounds.width / whole.width, bounds.height / whole.height)
    // WebKit measures its page in whole points. Steps of 1/200 give whole sides.
    scale = max(0.25, (fit * 200).rounded(.down) / 200)
    let size = NSSize(width: whole.width * scale, height: whole.height * scale)
    device = backingAlignedRect(
      NSRect(
        x: (bounds.width - size.width) / 2, y: (bounds.height - size.height) / 2,
        width: size.width, height: size.height), options: .alignAllEdgesNearest)
    let left = turned && rotation == .left ? chin : edge
    let origin = backingAlignedRect(
      NSRect(x: device.minX + left * scale, y: device.minY + edge * scale, width: 1, height: 1),
      options: .alignAllEdgesNearest
    ).origin
    // WebKit rounds the page size down. A hair less zoom keeps 600 from being 599.
    web.pageZoom = scale * 0.99999
    web.frame = NSRect(
      origin: origin, size: NSSize(
        width: (page.width * scale).rounded(), height: (page.height * scale).rounded()))
  }

  override func draw(_ dirty: NSRect) {
    (layout == .kindle ? NSColor.windowBackgroundColor : .white).setFill()
    bounds.fill()
    guard layout == .kindle else { return }
    NSColor(white: 0.13, alpha: 1).setFill()
    NSBezierPath(roundedRect: device, xRadius: 26 * scale, yRadius: 26 * scale).fill()
  }
}

extension Pilot: NSMenuItemValidation {
  func addView(to menu: NSMenu) {
    let item = menu.addItem(withTitle: "View", action: nil, keyEquivalent: "")
    let views = NSMenu(title: "View")
    func add(_ title: String, _ action: Selector, _ key: String, _ value: String? = nil,
             option: Bool = false) {
      let entry = views.addItem(withTitle: title, action: action, keyEquivalent: key)
      entry.target = self
      entry.representedObject = value
      entry.keyEquivalentModifierMask = option ? [.command, .option] : [.command]
    }
    for (index, layout) in DeskLayout.allCases.enumerated() {
      add(layout.title, #selector(chooseLayout), String(index + 1), layout.rawValue)
    }
    views.addItem(.separator())
    add("Turn Preview Upright", #selector(toggleUpright), "u", option: true)
    add("Small Window on Top", #selector(togglePinned), "t", option: true)
    views.addItem(.separator())
    for (index, view) in DeskView.allCases.enumerated() {
      add(view.title, #selector(chooseView), String(index + 1), view.rawValue, option: true)
    }
    views.addItem(.separator())
    for rotation in DeskRotation.allCases {
      add(rotation.title, #selector(chooseRotation), String(UnicodeScalar(rotation.arrow)!),
          rotation.rawValue, option: true)
    }
    item.submenu = views
  }

  func validateMenuItem(_ item: NSMenuItem) -> Bool {
    let value = item.representedObject as? String
    switch item.action {
    case #selector(chooseLayout): item.state = value == look.layout.rawValue ? .on : .off
    case #selector(chooseView): item.state = value == deskView.rawValue ? .on : .off
    case #selector(chooseRotation): item.state = value == stage?.rotation.rawValue ? .on : .off
    case #selector(toggleUpright):
      item.state = look.upright ? .on : .off
      return loaded && look.layout == .kindle
    case #selector(togglePinned): item.state = window?.level == .floating ? .on : .off
    default: return true
    }
    return loaded
  }

  @objc func chooseLayout(_ sender: NSMenuItem) {
    guard let next = DeskLayout(rawValue: sender.representedObject as? String ?? "") else { return }
    if window.level == .floating { togglePinned(sender) }
    setLayout(next)
  }

  @objc func chooseView(_ sender: NSMenuItem) { choose("view", sender) }
  @objc func chooseRotation(_ sender: NSMenuItem) { choose("rotation", sender) }

  // The page makes the edit, so it saves and syncs like a tap on the reader.
  private func choose(_ key: String, _ sender: NSMenuItem) {
    guard let value = sender.representedObject as? String else { return }
    web.evaluateJavaScript("!!window.deskLook && deskLook.choose('\(key)','\(value)')") { done, _ in
      if done as? Bool != true && !self.smoke { NSSound.beep() }
    }
  }

  @objc func toggleUpright(_ sender: Any?) {
    look.upright.toggle()
    rememberLook()
    let before = stage.turned
    stage.upright = look.upright
    if stage.turned != before { turnWindow() }
    look.turned = stage.turned
    web.evaluateJavaScript("window.deskLook && deskLook.upright(\(look.upright))")
  }

  @objc func togglePinned(_ sender: Any?) {
    guard !window.styleMask.contains(.fullScreen) else { NSSound.beep(); return }
    if window.level == .floating {
      let earlier = look.unpin()
      // Taking the name back also moves the window to its saved place.
      let place = window.frame
      window.setFrameAutosaveName(look.frameName)
      window.setFrame(place, display: false)
      if earlier == look.layout { resize(to: oriented(look.size(for: earlier))) }
      else { setLayout(earlier) }
      window.level = .normal
      look.turned = stage.turned
      return
    }
    look.keep(oriented(window.contentLayoutRect.size), for: look.layout)
    look.pin()
    window.setFrameAutosaveName(look.frameName)
    setLayout(.kindle)
    window.level = .floating
    resize(to: oriented(NSSize(width: 334, height: 452)))
  }

  func setLayout(_ next: DeskLayout) {
    guard next != look.layout else { return }
    // The small window is never the usual size of a layout.
    if !window.styleMask.contains(.fullScreen) && window.level != .floating {
      look.keep(oriented(window.contentLayoutRect.size), for: look.layout)
    }
    look.layout = next
    rememberLook()
    stage.layout = next
    look.turned = stage.turned
    window.contentMinSize = next.minimum
    resize(to: oriented(look.size(for: next)))
    web.evaluateJavaScript("window.deskLook && deskLook.layout('\(next.rawValue)')")
  }

  func followTransparency() {
    NSWorkspace.shared.notificationCenter.addObserver(
      forName: NSWorkspace.accessibilityDisplayOptionsDidChangeNotification, object: nil, queue: .main
    ) { [weak self] _ in
      guard let self = self else { return }
      self.rememberLook()
      self.web.evaluateJavaScript("document.documentElement.toggleAttribute('data-solid',\(LookChoice.solid));document.documentElement.toggleAttribute('data-contrast',\(LookChoice.contrast))")
    }
  }

  // A reload starts from the current choice.
  private func rememberLook() {
    let scripts = web.configuration.userContentController
    scripts.removeAllUserScripts()
    scripts.addUserScript(WKUserScript(
      source: look.script, injectionTime: .atDocumentStart, forMainFrameOnly: true))
  }

  // Sizes are kept for an upright device and swapped while it is turned.
  private func oriented(_ size: NSSize) -> NSSize {
    stage.turned ? NSSize(width: size.height, height: size.width) : size
  }

  private func turnWindow() {
    let size = window.contentLayoutRect.size
    resize(to: NSSize(width: size.height, height: size.width))
  }

  func show(layout: DeskLayout, rotation: DeskRotation, view: DeskView, chosen: Bool) {
    let before = stage.turned
    deskView = view
    stage.rotation = rotation
    // A launch keeps the saved window, unless the desk was turned since then.
    if !reported && look.firstRun { resize(to: oriented(look.size(for: look.layout))) }
    else if stage.turned != (reported ? before : look.turned) { turnWindow() }
    if !reported { shapedFor = rotation }
    reported = true
    look.turned = stage.turned
    // Only turning the desk changes the window. Choosing the same rotation again
    // used to throw away the size the person had given it.
    guard chosen && layout == .wide && !window.isZoomed && !window.styleMask.contains(.fullScreen)
    else { return }
    let size = window.contentLayoutRect.size
    // A short screen cuts the portrait window until it is wider than tall, so its
    // shape alone cannot tell. The page reports a turn before it says who chose it,
    // so the stage already has the new rotation here.
    let stillNarrow = shapedFor == .portrait && rotation != .portrait && size.width < 800
    shapedFor = rotation
    if stillNarrow || (rotation == .portrait) != (size.width < size.height) {
      resize(to: Self.wideSize(rotation))
    }
  }

  private static func wideSize(_ rotation: DeskRotation) -> NSSize {
    rotation == .portrait ? NSSize(width: 660, height: 940) : NSSize(width: 1040, height: 720)
  }

  private var available: NSRect? { (window.screen ?? NSScreen.main)?.visibleFrame }

  // A window never gets larger than the screen it is on.
  private static func clamped(_ frame: NSSize, to screen: NSSize?) -> NSSize {
    guard let screen else { return frame }
    return NSSize(width: min(frame.width, screen.width), height: min(frame.height, screen.height))
  }

  // What is left for the page when this size is asked for on this screen.
  private func fitting(_ content: NSSize) -> NSSize {
    let frame = window.frameRect(forContentRect: NSRect(origin: .zero, size: content)).size
    let size = Self.clamped(frame, to: available?.size)
    return window.contentRect(forFrameRect: NSRect(origin: .zero, size: size)).size
  }

  private func resize(to content: NSSize) {
    guard !window.styleMask.contains(.fullScreen) else { return }
    var frame = window.frameRect(forContentRect: NSRect(origin: .zero, size: fitting(content)))
    frame.origin = NSPoint(
      x: window.frame.midX - frame.width / 2, y: window.frame.midY - frame.height / 2)
    if let available {
      frame.origin.x = max(available.minX, min(frame.minX, available.maxX - frame.width))
      frame.origin.y = max(available.minY, min(frame.minY, available.maxY - frame.height))
    }
    window.setFrame(frame, display: true)
  }

  // Quitting is only a new LookChoice on the same store. The folder is disposable.
  static func checkChoices(_ folder: URL) -> Bool {
    let store = folder.appendingPathComponent("look").path
    func open() -> LookChoice { LookChoice(saved: UserDefaults(suiteName: store)) }
    let first = open()
    guard first.firstRun, first.layout == .kindle, first.upright, !first.turned, first.frameName == "PixelDeskWindow",
          LookChoice(saved: nil).frameName.isEmpty else { return false }
    first.keep(NSSize(width: 1100, height: 700), for: .wide)
    first.keep(NSSize(width: 10, height: 10), for: .kindle)
    first.layout = .wide
    first.turned = true
    first.upright = false
    let second = open()
    guard !second.firstRun, second.layout == .wide, second.turned, !second.upright,
          second.size(for: .wide) == NSSize(width: 1100, height: 700),
          second.size(for: .kindle) == NSSize(width: 668, height: 904) else { return false }
    // Pinned, then quit: the earlier layout, turn and window are kept.
    second.pin()
    second.layout = .kindle
    second.turned = false
    guard second.frameName.isEmpty, open().layout == .wide, open().turned, open().pinned == nil else { return false }
    guard second.unpin() == .wide, second.frameName == "PixelDeskWindow" else { return false }
    second.layout = .kindle
    guard open().layout == .kindle, !open().turned else { return false }
    print("Window choices survive a quit, pinned or not")
    return true
  }

  // Hidden smoke test. Drives the real menu items and reads the page back.
  func checkLayouts() {
    // Known answers, so the turning checks below cannot follow a wrong sum.
    let short = NSSize(width: 1024, height: 681)
    guard Self.clamped(NSSize(width: 660, height: 968), to: short) == NSSize(width: 660, height: 681),
          Self.clamped(NSSize(width: 1040, height: 748), to: short) == short,
          Self.clamped(NSSize(width: 1040, height: 748), to: NSSize(width: 1440, height: 900)) == NSSize(width: 1040, height: 748)
    else { fail("Window size sum failed."); return }
    guard let menu = smokeMenu, let views = menu.item(withTitle: "View")?.submenu
    else { fail("View menu is missing."); return }
    func pick(_ title: String) {
      guard let item = views.item(withTitle: title), let action = item.action,
            validateMenuItem(item) else { fail("View menu item failed: " + title); return }
      NSApp.sendAction(action, to: item.target, from: item)
    }
    func ticked(_ title: String) -> Bool {
      guard let item = views.item(withTitle: title) else { return false }
      return validateMenuItem(item) && item.state == .on
    }
    let flat = "innerWidth===600 && innerHeight===800 && document.body.dataset.layout==='kindle'"
    let turned = "innerWidth===800 && innerHeight===600 && getComputedStyle(el('frame')).webkitTransform==='none'"
    let reader = "!document.querySelector('#hero canvas') && getComputedStyle(document.body).backgroundColor==='rgb(255, 255, 255)' && document.querySelector('.row button + button').textContent==='Native test'"
    var steps: [(String, () -> Void, String, () -> Bool)] = [
      ("Kindle layout is the default", {}, flat + " && " + reader, { ticked("Kindle Layout") })
    ]
    // Odd window sizes must still give the page exactly 600 by 800.
    let odd = (0..<24).map { NSSize(width: 341 + 37 * $0, height: 777 + 11 * $0) }
    for size in odd + [NSSize(width: 668, height: 904)] {
      steps.append(("Kindle layout at \(size.width)", {
        self.window.setContentSize(size)
      }, flat, { self.stage.bounds.contains(self.stage.web.frame) }))
    }
    steps += [
      ("Rotation left", { pick("Rotation: Left") }, turned + " && state.rotation==='left' && " + reader,
       { self.stage.turned && ticked("Rotation: Left") }),
      ("Sideways preview", { pick("Turn Preview Upright") }, flat + " && getComputedStyle(el('frame')).webkitTransform!=='none'",
       { !self.stage.turned }),
      ("Upright preview", { pick("Turn Preview Upright") }, turned, { self.stage.turned }),
    ]
    // What a person must see, and must not see, in each view.
    let clear = "[...document.querySelectorAll('%')].every(e=>{const r=e.getBoundingClientRect();return r.width>40&&r.height>20&&r.left>-1&&r.top>-1&&r.right<innerWidth+1&&r.bottom<innerHeight+1})"
    let digits = "/\\d:\\d\\d/.test(el('viewBox').textContent)"
    let parts: [(DeskView, String, String)] = [
      (.simple, ".viewTime span,.viewDay span,.viewDate span", digits + " && !document.querySelector('.viewDial,#viewArt svg')"),
      (.clock, ".viewTime span,.viewDate span", "!document.querySelector('.viewDay,.viewDial,#viewArt svg')"),
      (.analogue, ".viewDial svg", "!document.querySelector('.viewTime,#viewArt svg')"),
      (.wallpaper, "#viewArt svg,.viewPlaque .viewTime span", digits),
      (.photo, "#viewArt svg", "!document.querySelector('.viewTime,.viewDial,.viewPlaque')"),
    ]
    func at(_ x: String, _ y: String) -> String { "document.elementFromPoint(\(x),\(y))" }
    let middle = at("innerWidth/2", "innerHeight/2")
    // A button counts only where a person can click it. Zoom rounds 44 down a hair.
    let reach = "['display','viewBack'].every(id=>{const b=el(id),r=b.getBoundingClientRect();return r.width>43.9&&r.height>43.9&&r.left>=0&&r.top>=0&&r.right<=innerWidth&&r.bottom<=innerHeight&&b.contains(" + at("r.left+r.width/2", "r.top+r.height/2") + ")})"
    func allSix(_ place: String) {
      for (view, shown, rest) in parts {
        steps.append(("\(view.title) view, \(place)", { pick(view.title) },
          "state.view==='\(view.rawValue)' && el('view').contains(\(middle)) && document.querySelectorAll('\(shown)').length>=\(shown.split(separator: ",").count) && " +
            clear.replacingOccurrences(of: "%", with: shown) + " && " + rest,
          { ticked(view.title) }))
        steps.append(("Leaving \(view.title), \(place)", {
          self.web.evaluateJavaScript(middle + ".closest('#view').click()")
        }, "el('view').hidden && !el('home').hidden && " + reach, { true }))
      }
      steps.append(("Desk view, \(place)", { pick("Desk") },
        "state.view==='desk' && el('view').hidden && el('viewBack').hidden && el('home').contains(\(middle))",
        { ticked("Desk") }))
    }
    allSix("turned")
    steps.append(("Raw preview", { pick("Turn Preview Upright") }, flat, { !self.stage.turned }))
    allSix("raw")
    steps += [
      ("Upright again", { pick("Turn Preview Upright") }, turned, { self.stage.turned }),
      ("First launch of a turned desk", {
        self.reported = false
        self.stage.rotation = .portrait
        self.window.setContentSize(self.look.size(for: .kindle))
        self.show(layout: .kindle, rotation: .left, view: .desk, chosen: false)
      }, turned, { self.window.contentLayoutRect.width > self.window.contentLayoutRect.height && self.look.turned }),
      ("Small window", { pick("Small Window on Top") }, turned,
       { self.window.level == .floating && self.stage.scale < 0.6 }),
      ("Usual size again", { pick("Small Window on Top") }, turned,
       { self.window.level == .normal && self.stage.scale > 0.6 && ticked("Kindle Layout") }),
      ("Wide before pinning", { pick("Wide Layout") }, "document.body.dataset.layout==='wide'", {
        ticked("Wide Layout") && self.window.contentLayoutRect.width > 800
      }),
    ]
    allSix("wide")
    let portrait = fitting(Self.wideSize(.portrait)), sideways = fitting(Self.wideSize(.left))
    func page(_ size: NSSize) -> String { "innerWidth===\(Int(size.width)) && innerHeight===\(Int(size.height))" }
    steps += [
      ("Small window from wide", { pick("Small Window on Top") }, turned,
       { self.window.level == .floating && self.stage.scale < 0.6 && ticked("Kindle Layout") }),
      ("Wide after pinning", { pick("Small Window on Top") }, "document.body.dataset.layout==='wide' && innerWidth>800",
       { self.window.level == .normal && ticked("Wide Layout") }),
      ("Kindle size survives pinning", { pick("Kindle Layout") }, turned, { self.stage.scale > 0.6 }),
      ("Small window before a layout", { pick("Small Window on Top") }, turned, { self.window.level == .floating }),
      ("Wide layout", { pick("Wide Layout") }, "document.body.dataset.layout==='wide' && innerWidth>800 && !!document.querySelector('#hero canvas')",
       { self.window.level == .normal && ticked("Wide Layout") && self.stage.web.frame == self.stage.bounds }),
      ("The same rotation keeps the window", {
        self.window.setContentSize(NSSize(width: 1100, height: 690))
        self.show(layout: .wide, rotation: self.stage.rotation, view: .desk, chosen: true)
      }, "innerWidth===1100", { self.window.contentLayoutRect.width == 1100 }),
      // Through the menu, as a person turns it. A short screen allows less.
      ("Turning the desk turns the window", { pick("Rotation: Portrait") },
       "state.rotation==='portrait' && " + page(portrait), { self.window.contentLayoutRect.size == portrait }),
      ("And back", { pick("Rotation: Left") },
       "state.rotation==='left' && " + page(sideways), { self.window.contentLayoutRect.size == sideways }),
      ("Clock right", { pick("Rotation: Right") }, "state.rotation==='right' && !document.getElementById('frame').hidden",
       { ticked("Rotation: Right") }),
    ]
    func run(_ index: Int, _ tries: Int) {
      guard !stopping else { return }
      if index == steps.count { waitForSave(); return }
      let (name, act, script, native) = steps[index]
      if tries == 0 { act() }
      web.evaluateJavaScript(script) { value, _ in
        if value as? Bool == true && native() { run(index + 1, 0); return }
        if tries == 20 {
          self.web.evaluateJavaScript("[innerWidth,innerHeight,state.view,state.rotation].join(' ')") {
            found, _ in
            self.fail("Layout check failed: \(name), scale \(self.stage.scale), page \(found ?? "")")
          }
          return
        }
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { run(index, tries + 1) }
      }
    }
    run(0, 0)
  }
}
