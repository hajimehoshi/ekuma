// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package jstest

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"testing"
)

// mjsunitOrdinaryScripts lists tests that declare --allow-natives-syntax and run as ordinary JavaScript.
var mjsunitOrdinaryScripts = map[string]string{
	"array-feedback.js":                                          "d16ce4637cdc92eb343d68ec31f5eb14acc4be7293b1c6a615c69a6378e34dfb",
	"array-iterator-prototype-next.js":                           "c6efcd5e5a25f57c7091945dff30c3ea9a62180c8529a0f50e22e1d557327cf5",
	"array-push-hole-double.js":                                  "9056fc9a837354ed1356d046cc0f719652103fb2c4cee2d2565a7eef874e7a05",
	"clone-ic-representation.js":                                 "3c9013fd123ca796bfca2bdf53b1d0e1704cd60b84ffd5e0d4178c645b997ee5",
	"compare-nil.js":                                             "e191a0c3105cf06a5e2335c7b76d4bd9afede59c0aac2e53d0bc6202e564e217",
	"compiler/escape-analysis-10.js":                             "fdeb5e4b1ecbc6641e6649ab5be255b934e0d5ca287e2ed73a956bc6609c15a7",
	"compiler/regress-445876.js":                                 "9219a95f9639995de71f86091db1a2af30149aef04ef159a5bedafb5c8d96a78",
	"compiler/regress-625558.js":                                 "3b699bc4e629868131c6fb6514f5928073810123ea1d29bf7e9f83893972c02a",
	"compiler/regress-729369.js":                                 "fa44e43f0fd63bc58acf4fc1fdf0d9b22938fbb0815f108d68126ad2c20c3559",
	"compiler/regress-890057.js":                                 "2dd863f298367359bcc736015d1ca7e217397e267a95fd874e0a67ff44247af1",
	"compiler/regress-902608.js":                                 "d805006229bf64e277c844e91a0bfa9e797f937d3f64b4842db709632b99750e",
	"compiler/regress-max.js":                                    "19f16c8a07b4eaee40fc272755d79e0e6838b386ab82b1e6b94735731409a9fb",
	"compiler/regress-ntl-effect.js":                             "8ddd91b82531a3ac4cc6ae4cd0700f7dcf708b14f4a1652bcc1118e7694c4f74",
	"dataview-growablesharedarraybuffer.js":                      "0c4f31d6c38937bfde18ff61e10373da2f07ac95e683a982fda888892c3044f8",
	"es6/class-computed-property-names-super.js":                 "8eade0b7de0d191fef5b09ce54ca6c8e4536f67f62d46dbc74dded1c72433aab",
	"es6/classes-accesors.js":                                    "385e28891eb711f00addb47f76685d572cd22e08069a198a0ad72609218663fd",
	"es6/classes-name-binding.js":                                "12d4e8f08ba746a684be7aa6a9aea43d2e3950fb16b428bf01938055f38f2e89",
	"es6/classes-proto.js":                                       "dcf2425cbc1a71e8590eaa5393d9ae3a7d9d828ff0a14b30c20bf051dfe0daf9",
	"es6/classes-proxy.js":                                       "009d8db4fbe43ec7b4e8df35398627f6cb088ac88ec71c90da23c3e3ab384720",
	"es6/classes-restricted-properties.js":                       "7d197f2602328884c1d705562d4d439170c29a76c4d147f1e86460b75fa42b88",
	"es6/classes-test-super.js":                                  "85a8f3381fe4733c3b87372e6b9e1664d522d293ce6ecee277298dbeff8b0f9f",
	"es6/classes.js":                                             "cf7c4c358a6b7a7411e9abaf583b02fde6e334150c8113f6c7a43e514e70556e",
	"es6/collections.js":                                         "c4f3699775b3c953b3cc0b2401484ec2488dc9557af3cacee63730befce98bb0",
	"es6/computed-property-names-super.js":                       "6db2b39cc8ecd9e1a895435992757d7c9c3a8f237ddd444b7e67834afe664a4b",
	"es6/for-of-array-iterator-optimization-custom-prototype.js": "f76f3510a0c1a065030d0c8393054c0ff01decb75f7fea85865262ebbed5d150",
	"es6/generators-objects.js":                                  "cd6a676982b654900813ac963c939dbe0124b11db912995e6e17d9a9deaee73c",
	"es6/object-literals-super.js":                               "f93eaf37479e15bfdc6d6f02bec22ae6f76b6ac8cf2fa0c3de2976c469fe244e",
	"es6/string-fromcodepoint.js":                                "550062451dcb8faad73a63a2ac7fd291a8cb0c6758db23a33e107840522f425d",
	"global-prototypes.js":                                       "43d2f0043e6cad78d4ccfcd08c9ca275059b80249ab6bf2d48f3f27ca3fb0f5c",
	"harmony/atomics-waitasync.js":                               "6260f5718afa5bb10be0c8e43da4f28d2bf4de4e2bbfcc2ed66b69ed5b55a8ab",
	"harmony/bigint/exp.js":                                      "0b4a80b5d97b2e8e1b360a3f64751992a83547caa552b5993472ed6eb30e4369",
	"harmony/bigint/json.js":                                     "2c96c4e84270fedec8247cebb616ee43745b908da92af677fc0d1b5448226221",
	"keyed-load-dictionary-stub.js":                              "e07f7ea7b4ce9cf8b4addc6416e23724d452a7605ec59ae68875f89aeea5c20c",
	"keyed-load-generic.js":                                      "89fcd21214929fc22664b1b64b690a85cfbc47173fc316457b9e9852ebdd1cb5",
	"maglev-470137280.js":                                        "adc91ca26d0f97eba8cfcd75c9891d66b8a62b2f49a6ac987caebfd4149f20e4",
	"maglev/lda-module-variable-import.mjs":                      "1796a36311aef937f52de23253c295a46a47e396ce897412f312c300f4d1c8b6",
	"maglev/regress-1407606.js":                                  "040ac99d906153645c972100af3f6f74bd6195393907f7cdbdd49bc20f6f5893",
	"maglev/regress-1466928.js":                                  "c899e2eafa15df4fbef13d5ff1ac68787eb012025f8a612fd086eafee26c886d",
	"maglev/regress-409905368.js":                                "84f57b89afa81cd45bb29cbfc735d25ae7e8d156a44273ab426a8199b86e77f5",
	"maglev/regress-464323255.js":                                "22f2f04ae02978b9e26581fd394865e71fa13d8692ddd60ef37e8a4c54d227b3",
	"maglev/resumable-loop-context.js":                           "9fca7f77f506fa3323a467c3535c872257385c5ec55014c41aeecd32963b7c69",
	"math-sum-precise/array-iterator-modification-1.js":          "890178696332a022a60bf253d74f468c63bea55fbe3a346fb0a10de4e1860881",
	"math-sum-precise/array-iterator-modification-2.js":          "e8878463dc6609ecf7010819bdf4e9f944a24d4634a084bcab0a841b9dfbfc90",
	"math-sum-precise/typed-array-iterator-modification-1.js":    "e39184456c0d02747fb0e90cf1d11a22a75df0b38cb6ed9eef1da9028501b40c",
	"math-sum-precise/typed-array-iterator-modification-2.js":    "fcf66cb571b30099f286a96f8a2fe5dd610d48a78cdb42f9858583c746d3e882",
	"math-sum-precise/typed-array-iterator-modification-3.js":    "1cd147a4dd15608c5aced55458c311ddbc9ae0ba91e0d322274e898048399c14",
	"math-sum-precise/typed-array-iterator-modification-4.js":    "c4baa0d0d5ddfbc690dc9970faaa5bdcff1f3ba59c9dd434cbec759a07b87817",
	"object-assign-regressions.js":                               "eadc4a61de2fd8e90b3db258c9a450301749e4af3ef33eea4ff3c187dcdcafd5",
	"regress-378102635.js":                                       "b93aed68c6b955d4a07317c51fcd0f9e4dff230f864b4ed8b8e2138c31780b8f",
	"regress-401652934.js":                                       "b7ed968d41c88b3bc0b7478e360f3024bce06fbc6bec8125aa73af9f95efa31a",
	"regress/regress-1002827.js":                                 "46b26a2bc9f1a8b3f34dad600e6713b081193a44fe4979138c3b2511c0d33368",
	"regress/regress-1199637.js":                                 "b58983d52e48d04784b4ff04a9b50c843d62ff72d427659d316d75669390eae2",
	"regress/regress-1208805.js":                                 "1d74b282207d20bdde5a7f7825b37394870e157fb9e833f8cace2d80031d0e73",
	"regress/regress-1365.js":                                    "ca7c5b861c0f17dc183f3e4fd2ffb49e8a64036d92da38929d7e981768485498",
	"regress/regress-1423703.js":                                 "67315f616e2a512055a09ea6855c94f4ce9cac605ef8385fac1ed294bca45dd2",
	"regress/regress-1429141.js":                                 "5bfa8010da49a3ff844494ddc411795f3163fc910b7ca70f22ccbda2b67b447e",
	"regress/regress-1446624.js":                                 "6df1d1dd9a507b0b1a83ec6d7a5356439a531ae7f9277702f7d2d23b5157e23c",
	"regress/regress-1455706.js":                                 "0d8d9a678b129a6c9ae59645651c93ebc97b61a2a4fec670eaafdfe09913b7da",
	"regress/regress-2836.js":                                    "02b993d08ad1b3f621aed3954a38bacf9e519099dc16451109c42cb5eb5ef973",
	"regress/regress-332745405.js":                               "70bef84e1a9c70bd05e635ab6be4491a33b0ef2e09ecda393f20195f489f8ef8",
	"regress/regress-334.js":                                     "c1db256b5861307652621a750af3166994bfd594a4ca363775d8c79e9aa6039c",
	"regress/regress-3687.js":                                    "0e0a4619c0e24b7e3d3d78d366c4e019274e8bba365db801ffac6b42616bb817",
	"regress/regress-369450.js":                                  "99e25aba521b233a5a7a749d29aa46fcb23048fd90c3e9b28193565707b8f570",
	"regress/regress-383781940.js":                               "cb79b705fdcdfdbd3c134acb7f446b4014531547b2e08a0e0711ffb1e23dd48e",
	"regress/regress-4027.js":                                    "7384ec1f46483fe6d72288086a4704444eda6ab2691543ed83cd2dc5917d0e19",
	"regress/regress-430201b.js":                                 "2592d0241157c856bdf662dca004ce4f68f294b3aa33d34d6d5af663cd0f31b9",
	"regress/regress-437713.js":                                  "c7cc6ddb3ba1a3029a33e28b9c4a2b5d04346dbf1995fea07d6d507fabc7403e",
	"regress/regress-448711.js":                                  "b8b2185f36ee463c67b4686f65722703fb31b90edcfe5368defd49310b2e9574",
	"regress/regress-450895.js":                                  "a690d874419650e52d7fcd3f28dceafce1e97ce997e3651c81513f9bffcb8644",
	"regress/regress-494388373.js":                               "6f685b78fc0a51c13ddcf7452bd1ba96ad5d0734924d39a115c45f8cb7e3141b",
	"regress/regress-501749462-ic.js":                            "c6e1103d9c343fe02466539187a213d63984ad0649e7cf52885ac20a64690aff",
	"regress/regress-525472602.js":                               "4886de55edff12e6c2db8c7e1e6ed56bd632943fd09fa4447ae043d3fce2d7c0",
	"regress/regress-559266116.js":                               "a05dc7f84d3aa890c61ab13be24c8202fd0bcdc755af2580352a5df645b9f5d2",
	"regress/regress-575823799.js":                               "bc50d8418e3d77d6a6fb51a510ae0e8d1e6fd42ab62f3acc5b5f7bda1ed507f8",
	"regress/regress-5763-1.js":                                  "5c61eca15a86b25c5bc757d55751826827c79cfcf7841e69bace252a20884dc2",
	"regress/regress-5763-2.js":                                  "61c46e42deca935b4905459f8c7f8be2e0b0c172a31fc850bdf51abce7f48ff8",
	"regress/regress-5772.js":                                    "c4ad891013f90b73ec20b03107ee02cd9a166ed7e6f402206fa88c841ccb20a7",
	"regress/regress-648373-sloppy-arguments-includesValues.js":  "c63ed1ca723fdfb412740f7931d824284c1d45efc6532b2ed9a0ce9e5c970c1c",
	"regress/regress-726636.js":                                  "d10312d60727bf4353154e7009c6b19970df0405f1fece07b3fbf11abe996e70",
	"regress/regress-8630.js":                                    "4edd8a157d53ab70a8947aeb6ae107e05146e4551eb78c95b42ed30a472bff2c",
	"regress/regress-948248.js":                                  "7d2e99c31cc969b588a082158242da6e827ba7fbad9933a6225e45600e023a3a",
	"regress/regress-956426.js":                                  "b17a3b9bad7738c0c44dbda1a33232e21468b8a7e28c0d8c4d3e99def889b649",
	"regress/regress-996391.js":                                  "1e9b42ec3e6c29b72ca1b9fabd7e215590a27ab65499c589ee32561a2baf74b8",
	"regress/regress-crbug-1158138.js":                           "885572e7d5418be8644314d8fdeeb36fb401351e0d29fa3c557f338513f8a754",
	"regress/regress-crbug-1309467.js":                           "368f18d5704c7a70a855c1951ef7da2176c834288162ac3717089a93acf79eb4",
	"regress/regress-crbug-157019.js":                            "d574990b67f3af08b1a6e37e53f3eee335e5000a94761a143a5d72c5187b2aaf",
	"regress/regress-crbug-349853.js":                            "9c882b5ed7037f75e411274ba740370d7e744463b8ec8b30f65655582e696a51",
	"regress/regress-crbug-351787.js":                            "9acce91c339826abe64499063803fc2e7c63c7ec4215ad0f4ac56a1e4bc497d1",
	"regress/regress-crbug-423687.js":                            "9bae7e3a1c4d0d70c30007502739726f8f1b0fd6ab0f5da29aa8d4f07a84c6aa",
	"regress/regress-crbug-436820.js":                            "4053764c6aa99d5b7655f53c7adff672c82d5028e7601354813d6dec632d574b",
	"regress/regress-crbug-561973.js":                            "4916d307f97fa9d32c0dcdfcee61d53eb211d611f8943ffc05e1739549d113b0",
	"regress/regress-crbug-580506.js":                            "98d2573a2d007d4cfa3dbda833ed4b7077f3aac80e7dd0407a81d02aa590522c",
	"regress/regress-crbug-618845.js":                            "a766d770b9c0ffcc871c543583aebc1ec7edff61c989b1eda0e86b05937f273f",
	"regress/regress-crbug-628573.js":                            "db9aaf9a2cedc4e5d775668b3b513561d184fd61d1697857f570299ec9c580fa",
	"regress/regress-crbug-630559.js":                            "ee13de227f1b5e81ffe804bd3b15faa204fff92cc4c80ec878f49cc709e2b2ae",
	"regress/regress-crbug-630951.js":                            "8e786bd79283970834f1479c1b69ad70966dab37e8288ac7e67d50976982e705",
	"regress/regress-crbug-635798.js":                            "972a5f538ed2031e97011ecf96ac678380f0023159f0e7ac69fedd525db0968c",
	"regress/regress-crbug-650973.js":                            "a28fd22c6e3bc85c496cdbfe42ce7751246152cebca2136b33d7b27bedd9c53d",
	"regress/regress-crbug-662907.js":                            "2ad6766b9b238ebce8ace5766d00337aae0298b4620941c2a5f159ef0da8c99d",
	"regress/regress-crbug-702058-1.js":                          "3ad89b3a87d425c9e7c3caece61f238f6b2bd2e6ff88ae5b8550482caaa5586f",
	"regress/regress-crbug-702058-2.js":                          "4b95f0a2c148b4fbe8d3803b2ea5db6f5b92903fa7f13e1d227406e94ed3cce3",
	"regress/regress-crbug-702058-3.js":                          "12abf5e7f265321186981a4d1a773c4acb2e8bb2678107e8d79f319f877c20c0",
	"regress/regress-crbug-716804.js":                            "f4059c63dbf7cf0b1dfeff7d0b2309dc16e2b1d3033fb39561d050261ad69c97",
	"regress/regress-crbug-752712.js":                            "3b7ba21bc572a25fc04d0d107d0c428423e1ba1f058c7d06cafec62b7cd4b294",
	"regress/regress-crbug-752846.js":                            "3c8466a7b2f788ef68c77b4684dc81a8b0f78b07cc9f12d204f2eeb304a48110",
	"regress/regress-crbug-820312.js":                            "1c8b1adbef94319c0d234a1f4d7d490b379a9e350aab6cea63ddacb1e2aaa169",
	"regress/regress-crbug-821159-1.js":                          "dec1ce716a2413e3a1cdd9fed98426163f6488ab96c0488f6de7bc28839614a7",
	"regress/regress-crbug-821159-2.js":                          "225cd9616c0a7850c6da276c9043f15c75264f796cfd510c2e53369174c1193c",
	"regress/regress-crbug-821159-3.js":                          "be91610d5fbb8420671891c46daebd650c311b4dd36d7fcf713394878daf72f4",
	"regress/regress-crbug-821159-4.js":                          "34e5fd3f47a380ae0fac813903d4488b94351b92f09cc14a6f3b4c59bfee70cb",
	"regress/regress-crbug-887891.js":                            "d17539b6b4b89e63ed0416f7f772853bd4a69169453382b6212c1acdd2f4ab03",
	"regress/regress-crbug-898785.js":                            "d43b3e2c5ac20228693e97c9c895b02dd705f7599476b9d1e904df1218c8ed92",
	"regress/regress-crbug-90771.js":                             "9222c86b32c6f5769c58d25a8d4434a410276ba3e1bee6133ae9079935b18a6b",
	"regress/regress-crbug-917076.js":                            "6c89fb3adffcda9e656aed47ed96f6b16addd0ede6dd47970b3f13241132dea3",
	"regress/regress-crbug-930948-base.js":                       "d7b35c731bf2b18f232a8a7d034da7ae0b01f91aa6a3dea806a5fd09bae9ec75",
	"regress/regress-crbug-980292.js":                            "468c272d17698abe453e48032fe5a7f4f2094444ef583bcfa3d6778a704a131b",
	"regress/regress-crbug-992914.js":                            "ed4a21a4132147a0b3f5c80169111671694cf45b68e7c8a67f2e15b671e482ce",
	"regress/regress-keyed-store-global.js":                      "f134712bd4eb57d8421550ba28c60cb583e638ec433b31f9521ec03e199f7aaa",
	"regress/regress-v8-5958.js":                                 "87dea5d2b41c77044b8a1b267033dee20f413b4f84452f0abef89d8110a49c2a",
	"regress/regress-v8-8357.js":                                 "889cc46212300ba7a546d62546e632ff2988412495b22390b29166503f830a56",
	"regress/regress-v8-8445-2.js":                               "2a7b1b1002c971826d7d25b06a3694e1e7e15e1aa6b27d07650af7dbdcf00b29",
	"regress/regress-v8-8445.js":                                 "28a9b1299eb76083d61d7c57baacc2aa42ff132966fca1730cab56a8c4b18c6e",
	"regress/regress-x87.js":                                     "cf78b362d15c7086ed1a215ffe406593aa7be456bc091ab1cecb6f243e05ce03",
	"samevalue.js":                                               "762c71c52aee6e10853ff2a4034310a992883e0bf5fa90175179f9a3c4193e42",
	"string-index.js":                                            "11062b8bfb29606bba5af0fdd1320a17c24bf6191b2bb643307b67bfef26216b",
	"turbolev/generator-loop-no-forward-edge.js":                 "fcbbf8e0a9cc0438e66b435b4bda38a6908623057ae9b7fc0523c809319ea575",
	"turbolev/nested-loop-osr-throw.js":                          "c4bd0a0564a4aabe74aba7aa71d9d5339954dd7419320da1f60e6c4ed4438eb1",
	"turbolev/regress-494058284.js":                              "83af67049ca388f2a8bc977b34e91c4182b32dcba2088edac1192ab844d06de7",
	"turboshaft/regress-417169470-4.js":                          "539b762f21ed45bdee4fcd78ecf1dbc2bc0d14112c4a0d9ed479505916b12540",
	"typedarray-with-resizable-buffer.js":                        "532ba77b0bff182473c64c555c073ae139deb9955bcce51943088840332679b9",
}

// checkedMjsunitOrdinaryScripts returns the selected test paths whose sources and shared helper match the reviewed versions.
func checkedMjsunitOrdinaryScripts(t *testing.T, checkout fs.FS, root, filter string) map[string]bool {
	t.Helper()
	check := func(file, want string) {
		t.Helper()
		src, err := fs.ReadFile(checkout, file)
		if err != nil {
			t.Fatal(err)
		}
		src = bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n"))
		if fmt.Sprintf("%x", sha256.Sum256(src)) != want {
			t.Fatalf("%s changed: review the --allow-natives-syntax exception", file)
		}
	}
	checked := map[string]bool{}
	for name, sum := range mjsunitOrdinaryScripts {
		file := path.Join("test/mjsunit", name)
		if inSuiteDir(file, root) && strings.Contains(file, filter) {
			check(file, sum)
			checked[file] = true
		}
	}
	if len(checked) != 0 {
		check("test/mjsunit/mjsunit.js", "b72b6d1b7d70598e1c96b12505cec7d4eeef48c0cd1f65f70fd2cd526a2d09dd")
	}
	return checked
}
