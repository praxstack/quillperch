// NOAA General Solar Position Calculations (fractional-year approximation).
// https://gml.noaa.gov/grad/solcalc/solareqns.PDF
// Coordinates are tenths of degrees, east and north positive. Pick events
// by civil date after applying the offset at each event, including DST.
function solarTimes(date, point, shift) {
  var result = [null, null], rad = Math.PI / 180;
  var lat = point[0] * rad / 10, lon = point[1] / 10;
  var midnight = Date.parse(date + "T00:00:00Z");
  for (var n = -1; n <= 1; n++) {
    var base = midnight + n * 86400000, year = new Date(base).getUTCFullYear();
    var jan = Date.UTC(year, 0, 1);
    var g = 2 * Math.PI * (base - jan) / (Date.UTC(year + 1, 0, 1) - jan);
    var c = Math.cos, s = Math.sin;
    var eq = 229.18 * (0.000075 + 0.001868*c(g) - 0.032077*s(g) -
      0.014615*c(2*g) - 0.040849*s(2*g));
    var dec = 0.006918 - 0.399912*c(g) + 0.070257*s(g) - 0.006758*c(2*g) +
      0.000907*s(2*g) - 0.002697*c(3*g) + 0.00148*s(3*g);
    var cosHour = (c(90.833 * rad) - s(lat)*s(dec)) / (c(lat)*c(dec));
    if (Math.abs(cosHour) > 1) continue;
    var arc = 4 * Math.acos(cosHour) / rad;
    for (var i = 0; i < 2; i++) {
      var utc = base + Math.round((720 - 4*lon - eq + (i ? arc : -arc))*60000);
      var local = utc + shift(utc) - midnight;
      if (local >= 0 && local < 86400000)
        result[i] = Math.min(1439, Math.round(local / 60000));
    }
  }
  return result;
}

function solarLabels(point) {
  function label(minutes) {
    return minutes === null ? "—" : timeText(pad(Math.floor(minutes / 60)) + ":" + pad(minutes % 60));
  }
  var times = solarTimes(day(), point, window.readerDesk.shift);
  return ["Sunrise " + label(times[0]), "Sunset " + label(times[1])];
}
function localDaylight() {
  var labels = solarLabels(state.solar);
  put("rise", labels[0]);
  put("set", labels[1]);
}

function setupDaylight() {
  var form = el("solarForm"), toggle = el("daylightSetup");
  var lat = el("sunLatitude"), lon = el("sunLongitude");
  function refresh() {
    lat.value = state.solar ? state.solar[0] / 10 : "";
    lon.value = state.solar ? state.solar[1] / 10 : "";
    el("clearDaylight").hidden = !state.solar;

    put("solarStatus", "");
  }
  function expand(open) {
    form.hidden = !open;
    toggle.setAttribute("aria-expanded", String(open));
    toggle.textContent = open ? "Cancel" : state.solar ? "Change location" : "Set location";
    if (open) {
      preview();
      form.scrollIntoView(false);
    } else refresh();
  }
  function coordinate(field, limit) {
    var text = field.value.trim().replace(",", ".");
    if (!/^[+-]?(?:\d+\.?\d*|\.\d+)$/.test(text) || Math.abs(Number(text)) > limit) return null;
    return Math.round(Number(text) * 10);
  }
  function preview() {
    var a = coordinate(lat,90), b = coordinate(lon,180);
    put("solarStatus", a === null || b === null ? "" : solarLabels([a,b]).join("  ·  "));
  }
  lat.oninput = lon.oninput = preview;
  function apply(point) {
    if (state.drafts) delete state.drafts.solar;
    if (point) state.solar = point;
    else delete state.solar;
    save();
    daylight(state.sun);
    tick();
    expand(false);
    page("home");
  }
  toggle.onclick = function () {
    if (!form.hidden && state.drafts && state.drafts.solar) {
      delete state.drafts.solar;
      save();
    }
    expand(form.hidden);
  };
  el("clearDaylight").onclick = function () { apply(null); };
  form.onsubmit = function (e) {
    e.preventDefault();
    var a = coordinate(lat,90), b = coordinate(lon,180);
    if (a === null || b === null) {
      put("solarStatus", a === null ? "Enter latitude from −90 to 90." : "Enter longitude from −180 to 180.");
      (a === null ? lat : lon).focus();
      return;
    }
    apply([a,b]);
  };
  expand(false);
}
