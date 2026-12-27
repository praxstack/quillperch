"""Network transitions without configuring an interface or changing DHCP."""

import unittest
from unittest.mock import patch
from urllib.error import HTTPError
from urllib.request import ProxyHandler, Request, build_opener

import home_desk


class HomeTest(unittest.TestCase):
    def test_network(self):
        signature = "IPv4.Router=10.0.0.1;IPv4.RouterHardwareAddress=aa:aa:aa:aa:aa:aa"
        sample = """<dictionary> {
  Addresses : <array> {
    0 : 10.0.0.7
  }
  InterfaceName : en0
  NetworkSignature : SIGNATURE
  Router : 10.0.0.1
}"""
        output = sample.replace("SIGNATURE", signature)
        self.assertEqual(
            home_desk.parse_links(output), {"en0": ("10.0.0.7", signature)}
        )
        self.assertFalse(home_desk.parse_links(sample))
        self.assertFalse(home_desk.parse_links(output.replace("en0", "utun0")))
        with patch("home_desk.links", return_value=home_desk.parse_links(output)):
            self.assertEqual(home_desk.addresses("other"), set())
            self.assertEqual(home_desk.addresses(signature), {"10.0.0.7"})

    def test_restart_and_host_boundary(self):
        with home_desk.Listeners(0) as listeners:
            listeners.sync(set(), "desk.local")
            self.assertFalse(listeners.active)
            listeners.sync({"127.0.0.1"}, "desk.local")
            server = listeners.active["127.0.0.1"]
            port = server.server_port
            opener = build_opener(ProxyHandler({}))

            def get(host, origin):
                req = Request(
                    f"http://127.0.0.1:{port}/clock",
                    headers={
                        "Host": f"{host}:{port}",
                        "Origin": f"http://{origin}:{port}",
                    },
                )
                with opener.open(req, timeout=2) as res:
                    return res.status

            self.assertEqual(get("desk.local", "desk.local"), 200)
            self.assertEqual(get("127.0.0.1", "127.0.0.1"), 200)
            for host, origin in [
                ("other.local", "other.local"),
                ("desk.local", "127.0.0.1"),
            ]:
                with self.assertRaises(HTTPError) as exc:
                    get(host, origin)
                exc.exception.close()
                self.assertEqual(exc.exception.code, 403)
            listeners.sync({"127.0.0.1"}, "new.local")
            self.assertIs(listeners.active["127.0.0.1"], server)
            with self.assertRaises(HTTPError) as exc:
                get("desk.local", "desk.local")
            exc.exception.close()
            listeners.sync(set(), "new.local")
            self.assertEqual(server.fileno(), -1)
            listeners.sync({"127.0.0.1"}, "desk.local")
            self.assertNotEqual(listeners.active["127.0.0.1"].fileno(), -1)


if __name__ == "__main__":
    unittest.main()
