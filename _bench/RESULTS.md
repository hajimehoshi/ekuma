# Engine comparison results

The results of the [engine comparison](README.md) for each benchmark. The summary in
[Results](README.md#results) gives the date and the machine of the measurement, and
[Method](README.md#method) explains how the times are measured and compared. The raw
outputs are [v8.txt](results/darwin_arm64/v8.txt) and
[micro.txt](results/darwin_arm64/micro.txt).

## V8 benchmark suite v7

Time relative to Ekuma's:

<!-- BEGIN jsbench V8.relative -->

```
                                                           go-quickjs     go-quickjs  modernc.org/                  QuickJS                   v8go           v8go
Benchmark     Ekuma  goja   Sobek  moejs  Paserati  otto   (interpreter)  (JIT)       quickjs       BeastJS  QJS    (C)      go-spidermonkey  (interpreter)  (JIT)
Richards      1.00    6.31   7.72  1.37    7.60     46.3   1.14           0.211        4.27         1.28      7.32  1.97     6.79             1.48           0.0554
DeltaBlue     1.00    5.70   7.15  1.47    6.75     53.8   1.07           0.139        4.47         1.63      6.53  2.04     6.92             1.47           0.0184
Encrypt       1.00   11.3   14.0   1.69    6.79     61.6   0.997          0.219        3.79         1.24       n/a  2.11     6.00             1.84           0.0427
Decrypt       1.00   11.5   14.1   1.70    6.80     60.1   1.03           0.267        3.77         1.32       n/a  2.18     5.97             1.89           0.0406
RayTrace      1.00   12.4   14.6   1.66   12.8      51.3   1.15           0.333        5.93         1.65     12.3   2.53     7.59             1.36           0.0441
Earley        1.00    6.50   8.74  1.36    5.74     44.2   1.05           0.674        3.97         1.58       n/a  2.23     3.87             0.903          0.0611
Boyer         1.00    7.38   9.62  1.25    7.43     53.8   0.922          0.437        4.03         1.13       n/a  1.98     5.22             1.09           0.0699
RegExp        1.00   15.4   15.7   1.47    8.28       n/a  0.933          0.330       12.6          1.71     39.2   9.68     8.65             0.817          0.303
Splay         1.00    4.37   6.67  1.17    4.79     32.8   1.03           0.649        3.20         1.02      5.99  1.63     4.64             0.974          0.278
NavierStokes  1.00   14.6   18.8   1.40    7.29     80.7   0.999          0.247        4.77         1.25     12.7   2.27     8.86             2.46           0.155
Geomean       1.00    8.78  11.0   1.44    7.20     52.4   1.03           0.312        4.67         1.36     11.0   2.44     6.26             1.35           0.0731
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                          go-quickjs     go-quickjs  modernc.org/                    QuickJS                   v8go           v8go
Benchmark     Unit  Ekuma   goja     Sobek    moejs   Paserati  otto      (interpreter)  (JIT)       quickjs       BeastJS  QJS      (C)      go-spidermonkey  (interpreter)  (JIT)
Richards      ms      1.18     7.52     9.12    1.62     8.99      54.6     1.35           0.251        5.04         1.51      8.60     2.32     7.99            1.75           0.0653
DeltaBlue     ms      2.04    11.6     14.6     2.99    14.3      110       2.19           0.283        9.23         3.30     14.0      4.15    14.5             3.02           0.0375
Encrypt       ms      1.75    19.8     24.8     2.95    11.9      107       1.72           0.382        6.55         2.18       n/a     3.76    10.4             3.20           0.0746
Decrypt       ms     32.3    368      462      55.0    219       1923      32.3            8.37       120           43.6        n/a    69.3    190              60.9            1.31
RayTrace      ms      8.04   100      119      13.9    102        412       9.26           2.65        47.7         13.2      98.8     20.3     61.1            11.1            0.360
Earley        ms      1.85    11.8     16.5     2.52    10.5       81.7     1.94           1.27         7.45         2.96       n/a     4.05     7.07            1.68           0.113
Boyer         ms     28.8    212      280      35.7    209       1545      26.5           12.4        113           33.0        n/a    56.0    150              31.1            2.04
RegExp        ms     14.6    229      230      22.0    123           n/a   13.6            4.91       184           24.9     573      141      128              12.2            4.43
Splay         µs    649     2871     4314     763     3211      21390     675            424         2071          677      3871     1052     3124             691            179
NavierStokes  ms     19.3    281      362      26.8    141       1556      19.3            4.76        92.2         24.2     243       43.3    171              47.1            2.94
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                         go-quickjs     go-quickjs  modernc.org/                   QuickJS                   v8go           v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS     (C)      go-spidermonkey  (interpreter)  (JIT)
empty_loop              1.00     16.7     17.7    1.94    10.1     n/a   0.515          0.608        5.95         1.00       8.77   1.73    11.0             2.41           0.230
empty_down_loop         1.00     16.8     16.4    1.84    10.6     n/a   0.443          0.605        5.82         1.02       8.35   1.74    10.6             2.15           0.234
empty_down_loop2        1.00     19.6     19.3    1.79    10.4     n/a   1.82           0.226        6.68         1.50      13.4    2.24    10.5             2.55           0.222
empty_do_loop           1.00     18.3     18.4    1.87    11.4     n/a   0.431          0.571        5.52         0.956      8.30   2.31     6.82            2.10           0.238
date_now                1.00      2.98     3.00   0.903    1.95    n/a   1.05           0.910        2.03         0.974      3.74   0.566    3.89            0.738          0.621
date_parse              1.00      2.33     2.39   1.55      n/a    n/a   1.09           1.09         5.65         1.10       6.22   2.05     2.45            2.86           2.67
prop_read               1.00     15.7     15.9    1.55    11.3     n/a   0.803          0.257        5.32         0.993     10.2    2.25    10.1             1.77           0.0973
prop_write              1.00     14.0     18.3    1.18    12.8     n/a   0.776          0.247        6.00         1.11      12.5    2.10    13.9             2.11           0.0685
prop_update             1.00     16.2     19.4    2.03    12.9     n/a   0.509          0.131        6.34         1.33      14.7    1.90    12.6             2.65           0.113
prop_create             1.00     10.9     10.2    2.23    13.1     n/a   1.87           1.35         5.09         1.53      11.4    2.35     3.46            0.929          0.352
prop_clone              1.00     26.6     26.6    1.38    10.8     n/a   0.743          0.802       10.8          2.93      17.5    6.09    39.7             0.206          0.158
prop_delete             1.00      9.44     9.39   2.00    12.9     n/a   1.16           1.15         4.25         1.65       6.72   2.11    13.3             0.905          0.728
array_read              1.00     16.3     16.7    2.18     9.94    n/a   0.931          0.318        5.88         1.07      12.4    2.63    13.4             3.15           0.233
array_write             1.00     12.2     12.3    1.32    11.9     n/a   0.747          0.384        6.00         1.18      33.6    1.74    14.0             3.75           0.0737
array_update            1.00     16.7     17.5    2.77    11.7     n/a   0.550          0.425        5.89         1.97      20.7    2.23    20.8             4.51           0.115
array_prop_create       1.00     14.6     17.1    3.33     6.97    n/a   1.16           0.680        3.98         1.27      13.7    1.78     8.02            2.06           0.280
array_slice             1.00     66.8     70.2    4.03    19.7     n/a   3.36           3.56        41.3          2.37      49.0   18.8      1.19            0.211          0.159
array_length_read       1.00     15.1     17.2    1.69    10.1     n/a   0.877          0.287        6.52         1.10      10.9    2.52    11.1             1.96           0.276
array_length_decr       1.00     14.4     15.2    8.21     8.57    n/a   0.964          0.659        8.52         2.06      12.0    3.02     9.51            3.58           2.45
array_hole_length_decr  1.00      7.63     8.28   3.87     6.50    n/a   0.439          0.305        5.70         2.90       9.05   3.14     4.42            1.66           1.14
array_push              1.00     10.9     11.6    1.56     8.62    n/a   0.731          0.217        4.92         0.907      8.73   1.45     7.01            0.983          0.121
array_pop               1.00     10.8     11.6    4.59    12.4     n/a   0.795          0.350       10.6          2.27      11.1    3.53    10.0             1.31           0.201
typed_array_read        1.00      7.31     7.69   1.42     5.14    n/a   0.710          0.137        2.89         1.11       5.26   1.16     6.53            1.45           0.101
typed_array_write       1.00      9.77    15.3    3.58    18.5     n/a   1.03           0.359        6.90         2.18      24.4    2.18    14.5             2.68           0.0534
arguments_read          1.00     22.3     20.0    1.17    10.4     n/a   1.09           0.112        5.34         0.827       n/a   1.87     6.37            1.37           0.150
arguments_strict_read   1.00     21.7     21.8    1.35    12.0     n/a   1.12           0.129        3.78         0.821       n/a   1.65     7.10            1.32           0.163
global_read             1.00     14.7     15.0    1.60     7.40    n/a   0.908          0.285        4.76         0.820      9.63   2.36    10.5             1.44           0.0624
global_write            1.00     31.7     32.1    2.27    18.2     n/a   1.02           0.797        7.15         0.961     20.1    2.08    18.9             2.21           0.118
global_write_strict     1.00     38.8     44.2    2.26    18.2     n/a   0.944          0.760        7.78         0.915     19.2    2.01    18.8             2.22           0.115
local_destruct          1.00      6.93     9.84   1.44    24.6     n/a   1.15           0.819        7.28         1.65      48.3    2.35    47.9             2.38           0.0920
global_destruct         1.00      8.54    11.3    1.03    20.0     n/a   0.857          0.772        5.19         1.22      13.2    1.70    39.6             1.96           0.132
global_destruct_strict  1.00     10.2     12.8    1.05    19.9     n/a   0.857          0.768        5.22         1.25      13.1    1.72    39.6             2.01           0.133
global_func_call        1.00      9.37     9.32   2.12     7.57    n/a   0.582          0.0968       5.64         0.891      7.21   1.85     8.34            2.08           0.0152
func_call               1.00     10.5     10.3    2.71     9.94    n/a   0.636          0.133        7.50         1.13       7.76   2.52     9.45            2.78           0.0192
func_closure_call       1.00     11.1     11.0    3.30    13.1     n/a   0.761          0.894        8.05         1.32       8.80   2.78    11.4             2.87           0.438
int_arith               1.00     16.3     19.2    1.83     8.30    n/a   0.827          0.329        6.24         0.922      9.73   2.20     9.65            2.16           0.0781
float_arith             1.00     16.5     18.4    1.34     6.55    n/a   0.586          0.204        4.37         0.860      8.30   1.83     8.28            2.34           0.103
map_set_string          1.00      3.63     3.83   0.890    4.76    n/a   0.922          0.591        3.73         1.31       4.48   1.24     4.23            0.519          0.189
map_set_int             1.00      3.31     3.49   0.967    5.31    n/a   0.861          0.658        2.93         0.918     62.0    1.03     4.18            0.745          0.179
map_set_bigint          1.00      3.85     3.88   1.36      n/a    n/a   0.839          0.533        3.12         0.841     87.1    0.829    4.48            1.08           0.714
map_delete              1.00      3.24     3.33   0.756    4.97    n/a   0.857          0.556        2.92         1.20        n/a   1.00     3.61            0.438          0.186
weak_map_set            1.00   2613     2276     39.0      3.09    n/a   1.02           1.35         2.32         0.950       n/a   0.754    3.57            0.650          0.301
weak_map_delete         1.00    231       64.0    1.07     4.82    n/a   1.50           1.21         2.68         0.785       n/a   0.965    4.18            0.733          0.319
array_for               1.00     11.0     13.0    1.50     7.77    n/a   0.779          0.245        5.04         0.863      8.37   1.96     9.63            2.26           0.175
array_for_in            1.00     13.6     14.7    2.23     6.26    n/a   0.519          0.481        5.33         1.75       7.92   2.25     4.28            0.896          0.777
array_for_of            1.00      5.73     7.51   1.06     6.74    n/a   0.489          0.339        5.40         1.06       6.04   1.74    68.1             3.00           0.326
math_min                1.00      7.14     8.02   1.80     5.86    n/a   1.04           0.110        5.04         1.23       6.40   1.21     8.96            1.29           0.0206
regexp_ascii            1.00      8.47     8.86   1.64     4.11    n/a   0.987          0.623        2.59         1.42      10.3    1.12     4.08            0.437          0.272
regexp_utf16            1.00      8.06     8.41   1.90     4.04    n/a   1.19           0.748        2.48         1.57      10.3    1.23     3.82            0.406          0.254
regexp_replace          1.00      6.83     7.17   2.28     3.93    n/a   1.26           0.819        3.72         2.09      42.8    5.12    15.9             0.661          0.518
string_length           1.00     18.7     28.5    1.53     9.33    n/a   0.763          0.243        6.94         0.844      9.43   2.30     9.83            2.16           0.173
string_build1           1.00     10.5     11.3    4.19    17.2     n/a   0.954          0.800        4.85         1.55      17.2    1.94     8.02            1.76           0.356
string_build1x          1.00     10.2     11.5    4.40    17.4     n/a   0.951          0.819        4.92         1.52      17.6    1.92     7.77            1.73           0.364
string_build2c          1.00      9.59    10.4    3.99    22.8     n/a   0.882          0.900        4.73         1.40      18.3    2.07     7.39            1.53           0.330
string_build2           1.00     10.4     11.6    4.25    17.7     n/a   0.995          0.819       10.0          1.85      19.1    6.08     8.25            1.76           0.362
string_build3           1.00     10.3     12.5    3.09    15.4     n/a   1.53           1.23         8.11         3.56      16.2    3.73     6.78            1.67           0.315
string_build4           1.00      2.78     3.05   1.12     4.58    n/a   0.971          0.197        2.49         1.33       4.68   1.53     2.25            0.435          0.0878
string_build_large1     1.00      9.00     9.98   3.45   695       n/a   0.899          1.03         9.61         1.34     181      4.88     7.27            1.49           0.987
string_build_large2     1.00      9.49    10.5    2.53   623       n/a   1.39           0.965        8.56         4.36     164      4.35     6.15            1.52           0.884
string_concat           1.00      6.57     6.61   6.51     7.24    n/a   1.12           1.07         4.44         2.35      15.3    2.68    16.5             0.831          0.750
string_array_join       1.00      5.97     6.08   2.20     3.05    n/a   0.746          0.604        3.64         1.37       7.60   2.57     2.21            1.01           0.954
string_template         1.00      4.75     4.76   8.15    10.6     n/a   2.85           1.69         5.46         2.16      20.2    2.56     7.00            1.95           1.45
int_to_string           1.00      5.82     5.86   2.05     5.71    n/a   1.48           0.994        4.35         1.75       7.47   1.67     3.15            0.938          0.275
int_toString            1.00      7.88     7.83   2.17     6.11    n/a   1.58           0.787        6.30         1.61       8.46   1.85     7.53            0.985          0.319
float_to_string         1.00      3.44     3.83   1.79     1.86    n/a   0.751          0.780        4.99         1.10       6.64   3.00     3.39            0.938          0.634
float_toString          1.00      3.47     3.52   1.85     2.41    n/a   0.831          0.897        5.80         1.07       7.54   3.09     4.70            0.994          0.674
float_toFixed           1.00      8.29     8.39   2.25     2.40    n/a   1.05           0.888        2.72         1.07       3.84   1.08     3.55            1.29           0.983
float_toPrecision       1.00      3.09     3.12   7.73     2.91    n/a   1.03           0.856        2.95         1.24       4.01   1.18     3.76            0.930          0.686
float_toExponential     1.00      3.08     3.06   8.05     3.11    n/a   1.20           0.932        3.02         1.29       4.08   1.28     3.87            0.954          0.679
string_to_int           1.00      9.05    11.9    5.35     6.03    n/a   1.46           0.148       12.4          5.10      16.9    5.69     5.85            1.40           0.377
string_to_float         1.00     10.2     11.3    4.39     6.09    n/a   1.48           0.293       12.9          7.83      14.9    5.98     6.72            2.44           1.63
bigint32_arith          1.00     19.9     20.6   13.0     19.7     n/a   0.898          0.173        8.15         3.99      12.2    2.23    12.1             2.38           0.445
bigint64_arith          1.00      8.94     9.44   5.64     8.92    n/a   0.411          0.0892       4.76         2.51       8.85   1.42     5.59            1.23           1.14
bigint256_arith         1.00      3.26     3.42   2.15     3.24    n/a   1.28           0.995        2.80         1.83       5.05   1.12     3.35            0.694          0.409
Geomean                 1.00     10.8     11.4    2.33     9.17    n/a   0.929          0.496        5.28         1.42      12.3    2.08     7.77            1.39           0.262
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                      go-quickjs     go-quickjs  modernc.org/                     QuickJS                    v8go           v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati   otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS       (C)       go-spidermonkey  (interpreter)  (JIT)
empty_loop              ns      2.37      39.5       41.6      4.58      23.3   n/a      1.19           1.44        14.1          2.37     20.8       4.09     26.0             5.72          0.545
empty_down_loop         ns      2.39      39.3       39.3      4.40      25.2   n/a      1.06           1.41        13.6          2.39     19.9       4.16     25.7             5.01          0.547
empty_down_loop2        ns      2.45      48.6       46.9      4.33      25.5   n/a      4.46           0.545       16.5          3.62     34.5       5.54     26.6             6.30          0.542
empty_do_loop           ns      2.39      44.0       47.3      4.54      27.4   n/a      1.03           1.39        13.4          2.29     20.5       5.53     17.2             5.17          0.570
date_now                ns     40.7      121        118       35.3       79.2   n/a     42.8           37.8         81.7         39.7     149        23.1     156              29.9          24.3
date_parse              µs      1.38       3.18       3.29     2.15        n/a  n/a      1.51           1.51         7.68         1.51      8.59      2.83      3.44            3.97          3.72
prop_read               ns     11.8      185        187       18.1      133     n/a      9.50           3.00        62.0         11.7     120        26.9     119              20.9           1.14
prop_write              ns      7.95     112        146        9.50     102     n/a      6.17           1.94        47.2          8.91     99.3      16.8     110              17.0           0.542
prop_update             ns     14.3      232        273       28.5      186     n/a      7.29           1.88        88.6         19.0     211        26.6     180              37.8           1.60
prop_create             ns    244       2644       2507      557       3137     n/a    455            376         1238          373      2783       593       879             226            86.7
prop_clone              ns    131       3477       3472      180       1412     n/a     97.1          102         1373          372      2290       796      5042              26.1          20.5
prop_delete             ns    541       5111       5078     1082       6961     n/a    630            625         2298          885      3638      1171      7208             504           400
array_read              ns     24.0      394        408       52.4      237     n/a     22.6            7.63       141           25.6     296        63.1     327              78.2           5.58
array_write             ns     18.6      228        229       24.6      222     n/a     13.9            7.16       112           22.1     626        32.4     262              69.5           1.37
array_update            ns     28.7      477        500       79.3      335     n/a     15.8           12.4        169           56.5     594        64.2     595             129             3.30
array_prop_create       µs      6.64      96.4      111       22.1       46.3   n/a      7.70           4.52        26.3          8.40     91.0      11.7      52.1            13.6           1.82
array_slice             ns    540      36084      36893     2175      10343     n/a   1816           1890        21784         1243     26432     10138       635             114            83.6
array_length_read       ns     10.6      159        183       18.0      104     n/a      9.16           3.01        68.0         11.6     116        26.7     114              20.3           2.90
array_length_decr       µs      6.98      99.7      106       57.0       59.8   n/a      6.73           4.60        59.3         14.3      83.8      21.0      66.4            25.0          17.0
array_hole_length_decr  µs     15.0      113        124       58.0       99.0   n/a      6.62           4.62        86.7         44.1     136        47.5      66.4            24.9          17.1
array_push              µs      7.88      87.0       87.1     12.3       68.6   n/a      5.90           1.68        38.4          7.10     68.8      11.2      55.1             7.45          0.931
array_pop               µs      6.48      70.5       74.9     29.7       79.8   n/a      5.15           2.26        68.2         14.7      71.7      23.1      64.8             8.46          1.31
typed_array_read        ns     54.6      396        412       77.2      281     n/a     38.8            7.32       159           60.7     285        62.9     357              77.2           5.59
typed_array_write       ns     25.2      245        385       98.4      474     n/a     27.0            9.59       174           55.0     614        54.5     367              66.9           1.42
arguments_read          ns    180       4428       3617      219       2126     n/a    166             19.3        904          126          n/a    374      1150             226            27.1
arguments_strict_read   ns    152       3316       3319      206       1824     n/a    171             19.6        580          126          n/a    252      1076             202            24.8
global_read             ns     11.1      163        164       17.9       84.3   n/a     10.0            3.12        52.1          8.96    105        26.3     116              16.1           0.684
global_write            ns      6.83     217        220       15.5      124     n/a      6.93           5.44        48.6          6.56    138        14.2     129              15.1           0.803
global_write_strict     ns      7.11     316        314       15.9      129     n/a      7.06           5.47        55.3          6.58    139        14.3     131              15.8           0.813
local_destruct          ns     79.0      543        793      116       1982     n/a     91.3           65.1        575          130      3819       186      3768             189             7.38
global_destruct         ns     97.8      836       1103      101       1953     n/a     84.0           76.2        507          120      1289       166      3863             191            12.9
global_destruct_strict  ns     97.7      995       1254      103       1946     n/a     83.9           75.0        509          121      1280       167      3865             194            13.1
global_func_call        ns     31.4      335        292       66.4      238     n/a     18.1            3.01       175           27.6     225        57.5     262              65.3           0.479
func_call               ns     23.0      255        237       64.8      247     n/a     16.4            3.06       182           26.7     180        58.9     216              64.6           0.471
func_closure_call       ns     21.9      242        238       72.4      286     n/a     16.7           19.3        174           29.0     193        60.9     245              62.3           9.57
int_arith               µs      4.31      70.0       84.2      8.03      36.4   n/a      3.56           1.43        27.3          3.97     42.6       9.46     41.7             9.34          0.336
float_arith             µs      7.11     115        131        9.43      46.3   n/a      4.09           1.45        31.1          6.11     58.2      12.8      59.0            16.6           0.726
map_set_string          µs    105        380        401       93.1      498     n/a     96.0           61.5        388          137       467       129       443              54.3          19.8
map_set_int             µs     73.6      244        257       69.5      390     n/a     61.1           48.0        215           65.9    4536        75.9     304              54.3          13.2
map_set_bigint          µs     99.1      385        389      135           n/a  n/a     83.2           53.0        309           83.3    8633        83.2     447             108            71.0
map_delete              µs    129        416        430       99.2      649     n/a    111             71.7        375          156          n/a    127       463              56.5          24.3
weak_map_set            µs     59.6   154980     135714     2321        184     n/a     61.2           80.3        138           56.6        n/a     45.0     212              38.9          17.9
weak_map_delete         µs    111      25236       7091      118        537     n/a    165            133          298           88.2        n/a    107       460              80.2          34.7
array_for               ns    548       6008       6979      826       4219     n/a    429            134         2781          464      4616      1084      5279            1236            94.8
array_for_in            µs      1.50      20.3       22.0      3.34       9.35  n/a      0.780          0.723        8.00         2.64     11.8       3.38      6.43            1.34          1.16
array_for_of            ns    770       4407       5798      825       5203     n/a    376            261         4154          823      4687      1342     52459            2327           252
math_min                µs     13.2       93.8      105       23.6       76.8   n/a     13.5            1.45        66.0         16.3      84.5      16.0     118              16.9           0.270
regexp_ascii            µs     96.1      811        841      159        403     n/a     95.2           59.8        250          138      1009       109       397              42.0          26.3
regexp_utf16            µs    104        836        876      195        421     n/a    124             77.3        253          162      1056       127       396              42.1          26.3
regexp_replace          µs    117        797        839      266        458     n/a    146             96.3        436          244      4956       592      1862              77.1          60.5
string_length           ns     11.5      214        327       17.6      107     n/a      8.69           2.77        79.6          9.68    109        26.4     114              25.4           2.03
string_build1           µs      6.34      66.2       72.5     26.6      109     n/a      6.05           5.05        30.6         10.3     109        12.3      50.9            11.1           2.25
string_build1x          µs      6.25      63.2       72.4     27.1      107     n/a      5.86           5.04        31.0          9.58    109        12.0      47.9            10.7           2.27
string_build2c          µs      6.86      65.2       71.3     27.3      156     n/a      6.05           6.25        32.5          9.64    125        14.1      50.6            10.7           2.28
string_build2           µs      6.26      65.3       72.4     26.6      111     n/a      6.10           5.09        62.3         11.4     119        39.8      52.7            11.6           2.29
string_build3           µs      7.14      74.4       88.4     22.1      110     n/a     11.1            8.72        57.6         25.4     116        26.6      48.5            12.2           2.26
string_build4           µs     25.5       70.8       77.1     28.4      116     n/a     24.7            5.05        63.9         33.5     119        38.4      57.5            11.1           2.24
string_build_large1     µs    145       1314       1456      499     100377     n/a    131            149         1390          193     26097       712      1051             215           144
string_build_large2     µs    164       1555       1764      411     100809     n/a    227            158         1407          719     27005       729      1030             249           146
string_concat           ns    230       1509       1507     1499       1666     n/a    251            241         1023          540      3492       618      3738             190           168
string_array_join       ns    234       1391       1420      520        715     n/a    174            145          852          317      1756       599       514             235           223
string_template         ns    140        663        661     1133       1460     n/a    396            235          752          300      2812       355       978             272           203
int_to_string           ns     37.5      237        234       76.8      214     n/a     55.5           37.2        164           66.5     275        62.5     138              35.8          10.3
int_toString            ns     44.8      356        344       95.1      268     n/a     69.1           35.2        282           72.9     371        83.3     339              44.1          14.3
float_to_string         ns    132        454        506      236        259     n/a    100            103          660          146       878       398       449             126            87.0
float_toString          ns    136        481        478      258        326     n/a    114            120          794          146      1027       419       637             136            94.8
float_toFixed           ns    182       1508       1526      408        455     n/a    195            161          491          194       717       208       651             235           179
float_toPrecision       ns    188        590        597     1499        552     n/a    193            162          554          233       736       221       708             175           132
float_toExponential     ns    183        562        560     1485        569     n/a    212            170          553          232       746       227       691             172           121
string_to_int           ns      9.79      89.2      111       50.2       56.7   n/a     13.7            1.38       116           47.7     159        56.5      57.7            13.8           3.79
string_to_float         ns     12.5      128        132       54.9       79.0   n/a     18.5            3.67       162           95.7     182        72.1      79.9            30.6          19.0
bigint32_arith          µs      8.24     163        170      107        163     n/a      7.44           1.43        67.2         32.9      99.8      18.3      98.6            19.6           3.59
bigint64_arith          µs     18.1      162        171      102        162     n/a      7.47           1.60        85.6         45.7     160        25.7     102              22.4          20.7
bigint256_arith         µs     55.0      180        188      126        178     n/a     69.8           55.0        152          101       277        61.6     184              37.9          22.7
```

<!-- END jsbench Micro.time -->

## Missing results

<!-- BEGIN jsbench missing -->

- otto in V8 benchmark suite v7 (RegExp): `regexp.js: Line 1096:7 Invalid regular expression: re2: Invalid (?=) <lookahead> (and 1 more errors)`
- QJS in V8 benchmark suite v7 (Encrypt, Decrypt): `ReferenceError: setupEngine is not defined`
- QJS in V8 benchmark suite v7 (Earley, Boyer): `SyntaxError: Octal escape sequences are not allowed in strict mode`
- Paserati in QuickJS microbench (date_parse): `Runtime Error at date_parse (microbench.js:216:42): Uncaught exception: TypeError: d1.toGMTString is not a function`
- Paserati in QuickJS microbench (map_set_bigint): `Runtime Error at map_set_bigint (microbench.js:837:42): Uncaught exception: Error: bug in Map`
- otto in QuickJS microbench (all 74): `microbench.js: Line 91:18 Unexpected token ) (and 917 more errors)`
- QJS in QuickJS microbench (arguments_read, arguments_strict_read): `ReferenceError: sum is not defined`
- QJS in QuickJS microbench (map_delete, weak_map_set, weak_map_delete): `ReferenceError: len is not defined`

<!-- END jsbench missing -->

## Environment

<!-- BEGIN jsbench environment -->

|  | V8 benchmark suite v7 | QuickJS microbench |
| --- | --- | --- |
| date | 2026-12-20T14:52:59+09:00 | 2026-12-20T15:05:21+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.6.0-alpha.0.20261220050859-b0275bc747ad | v0.6.0-alpha.0.20261220050859-b0275bc747ad |
| github.com/dop251/goja | v0.0.0-20261218234239-9cb56fad7b37 | v0.0.0-20261218234239-9cb56fad7b37 |
| github.com/grafana/sobek | v0.0.0-20261214135830-32fe722227d3 | v0.0.0-20261214135830-32fe722227d3 |
| github.com/MoeForge/moejs | v0.1.1 | v0.1.1 |
| github.com/nooga/paserati | v0.10.1 | v0.10.1 |
| github.com/robertkrimen/otto | v0.5.1 | v0.5.1 |
| github.com/go-quickjs/go-quickjs | v0.48.0 | v0.48.0 |
| modernc.org/quickjs | v0.28.0 | v0.28.0 |
| github.com/liustack/beastjs | v0.36.0 | v0.36.0 |
| github.com/fastschema/qjs | v0.0.6 | v0.0.6 |
| github.com/bellard/quickjs | v0.0.0-20260604125329-3d5e064e9dd6 | v0.0.0-20260604125329-3d5e064e9dd6 |
| github.com/goccy/go-spidermonkey | v0.5.0 | v0.5.0 |
| github.com/tommie/v8go | v0.46.0 | v0.46.0 |
| rounds | 3 | 3 |
| benchtime | 1s | 200ms |
| load-start | 4.36 4.29 4.54 | 4.89 4.69 4.59 |
| load-end | 4.89 4.69 4.59 | 3.95 4.59 4.74 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
