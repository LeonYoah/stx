#!/usr/bin/env python3
# Licensed to the Apache Software Foundation (ASF) under one or more
# contributor license agreements.  See the NOTICE file distributed with
# this work for additional information regarding copyright ownership.
# The ASF licenses this file to You under the Apache License, Version 2.0
# (the "License"); you may not use this file except in compliance with
# the License.  You may obtain a copy of the License at
#
#    http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

from __future__ import annotations

import importlib.util
import pathlib
import unittest


MODULE_PATH = pathlib.Path(__file__).with_name("netns-port-bridge.py")
SPEC = importlib.util.spec_from_file_location("netns_port_bridge", MODULE_PATH)
assert SPEC and SPEC.loader
MODULE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MODULE)


class NetnsPortBridgeTests(unittest.TestCase):
    def test_parse_port_accepts_valid_port(self) -> None:
        self.assertEqual(MODULE.parse_port("5432"), 5432)

    def test_parse_port_rejects_invalid_port(self) -> None:
        with self.assertRaises(Exception):
            MODULE.parse_port("0")
        with self.assertRaises(Exception):
            MODULE.parse_port("65536")
        with self.assertRaises(Exception):
            MODULE.parse_port("not-a-port")

    def test_parser_accepts_reverse_modes(self) -> None:
        parser = MODULE.build_parser()
        for mode in ("host-forward", "netns-listen", "netns-forward", "host-listen"):
            args = parser.parse_args([mode, "--socket", "/tmp/bridge.sock", "--port", "18000"])
            self.assertEqual(args.mode, mode)



if __name__ == "__main__":
    unittest.main()
