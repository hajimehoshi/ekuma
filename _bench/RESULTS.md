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
                                                                       go-quickjs  modernc.org/                  QuickJS  v8go
Benchmark     Ekuma  goja   Sobek  moejs  Paserati  otto   go-quickjs  JIT         quickjs       BeastJS  QJS    (C)      --jitless  v8go
Richards      1.00    7.31   7.27  1.32    7.16     46.8   1.14        0.225        7.36         1.17      6.08   1.94    1.63       0.0408
DeltaBlue     1.00    8.34   7.14  1.45    6.78     57.3   1.16        0.179        7.01         1.53      6.38   2.41    1.52       0.0181
Encrypt       1.00   12.6   15.7   1.61    6.18     63.0   1.01        0.204        7.91         1.91       n/a   2.05    1.64       0.0382
Decrypt       1.00   13.3   12.8   1.51    5.84     55.8   0.918       0.201        7.33         1.15       n/a   1.89    1.67       0.0376
RayTrace      1.00   14.5   16.6   1.72   10.5      48.0   1.54        0.385        8.83         1.52     12.5    2.55    1.30       0.0419
Earley        1.00    8.46   8.03  1.17    5.04     41.6   1.25        0.656        6.30         1.35       n/a   2.03    0.721      0.0456
Boyer         1.00    8.94   8.94  1.08    6.22     53.2   0.828       0.489        7.31         0.967      n/a   1.60    0.874      0.0567
RegExp        1.00   17.4   16.5   1.73    9.80       n/a  1.13        0.837       17.4          1.90     47.2   10.9     0.900      0.338
Splay         1.00    5.84   6.21  0.978   4.29     29.3   0.971       0.689        3.76         0.858     4.47   1.21    0.703      0.130
NavierStokes  1.00   16.5   15.8   1.17    6.05     69.3   0.864       0.224        5.87         1.09     10.5    1.91    2.11       0.128
Geomean       1.00   10.7   10.7   1.35    6.55     50.2   1.06        0.348        7.36         1.30     10.1    2.28    1.22       0.0604
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                                      go-quickjs  modernc.org/                    QuickJS  v8go
Benchmark     Unit  Ekuma   goja     Sobek    moejs   Paserati  otto      go-quickjs  JIT         quickjs       BeastJS  QJS      (C)      --jitless  v8go
Richards      ms      1.25     9.14     9.10    1.65     8.96      58.6     1.43        0.281        9.21         1.47      7.60     2.42    2.04       0.0510
DeltaBlue     ms      2.06    17.2     14.7     3.00    14.0      118       2.40        0.370       14.5          3.15     13.2      4.96    3.13       0.0374
Encrypt       ms      1.93    24.3     30.3     3.10    11.9      122       1.95        0.394       15.3          3.68       n/a     3.96    3.17       0.0736
Decrypt       ms     35.6    473      456      53.8    208       1988      32.7         7.17       261           40.9        n/a    67.4    59.4        1.34
RayTrace      ms      8.73   127      145      15.0     91.3      419      13.4         3.36        77.1         13.2     109       22.3    11.3        0.366
Earley        ms      2.15    18.2     17.2     2.51    10.8       89.3     2.69        1.41        13.5          2.90       n/a     4.37    1.55       0.0978
Boyer         ms     34.7    310      310      37.6    216       1844      28.7        17.0        253           33.5        n/a    55.3    30.3        1.97
RegExp        ms     12.8    223      212      22.1    125           n/a   14.5        10.7        223           24.3     605      140      11.5        4.33
Splay         µs    880     5137     5468     861     3774      25750     855         606         3311          755      3934     1063     618        114
NavierStokes  ms     22.8    377      361      26.7    138       1582      19.7         5.10       134           25.0     239       43.5    48.2        2.92
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                                     go-quickjs  modernc.org/                   QuickJS  v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  go-quickjs  JIT         quickjs       BeastJS  QJS     (C)      --jitless  v8go
empty_loop              1.00     16.8     18.3    1.89     8.64    n/a   0.533       0.557        5.78         0.945      8.30   1.67    2.29       0.216
empty_down_loop         1.00     16.4     18.2    1.93    10.3     n/a   0.437       0.566        5.67         0.948      8.30   1.70    2.11       0.221
empty_down_loop2        1.00     18.9     19.4    1.74     9.62    n/a   1.73        0.550        7.53         1.46      13.3    2.18    2.72       0.216
empty_do_loop           1.00     18.0     18.1    1.79    10.4     n/a   0.415       0.873        6.88         0.920      9.19   2.95    3.98       0.254
date_now                1.00      3.26     3.26   0.964    2.19    n/a   1.00        0.946        2.60         1.08       4.00   0.606   0.818      0.647
date_parse              1.00      2.35     2.35   1.51      n/a    n/a   2.00        1.97         7.45         1.06       5.88   2.10    2.82       2.63
prop_read               1.00     17.1     18.5    1.76    12.6     n/a   0.778       0.245        7.01         0.984      9.89   2.20    1.72       0.0922
prop_write              1.00     16.6     16.3    1.08    11.1     n/a   0.671       0.242        7.19         0.999     11.0    1.90    1.88       0.0621
prop_update             1.00     18.7     18.4    1.96    11.9     n/a   0.557       0.106        6.83         1.27      14.1    1.83    2.71       0.107
prop_create             1.00      9.96    11.3    2.47    14.3     n/a   2.13        3.03         9.12         1.35      10.1    2.03    0.841      0.349
prop_clone              1.00     27.0     26.9    1.38    11.0     n/a   0.757       0.831       20.0          2.78      16.9    5.50    0.195      0.150
prop_delete             1.00     12.5     12.4    2.58    28.1     n/a   1.54        1.40        10.0          2.02       8.25   2.53    1.18       0.915
array_read              1.00     13.5     13.8    1.81     7.93    n/a   0.751       0.256        5.76         0.852      9.93   2.12    2.59       0.160
array_write             1.00     11.5     11.5    1.22    10.6     n/a   0.686       0.354        6.66         1.08      30.4    1.59    3.06       0.0688
array_update            1.00     15.5     17.8    2.46     9.69    n/a   0.485       0.374        6.33         1.87      20.1    2.32    4.70       0.136
array_prop_create       1.00     16.4     15.3    2.74     5.57    n/a   1.03        0.727        3.70         1.03      11.2    1.44    1.73       0.283
array_slice             1.00     50.4     58.3    3.94    16.5     n/a   3.46        3.44        76.9          1.68      36.4   14.0     0.173      0.150
array_length_read       1.00     15.7     15.7    1.52     8.58    n/a   0.885       0.247        7.79         1.03      10.8    2.46    2.07       0.261
array_length_decr       1.00     16.1     15.7    7.99     8.32    n/a   1.00        0.816       15.4          1.95      11.6    3.00    3.64       2.61
array_hole_length_decr  1.00      7.95     8.61   4.02     6.92    n/a   0.464       0.377        9.60         2.86       8.94   2.85    1.66       1.10
array_push              1.00      9.71    10.5    1.39     7.41    n/a   0.708       0.313        5.35         0.761      6.85   1.21    0.808      0.102
array_pop               1.00     11.4     11.6    4.39    12.3     n/a   1.43        0.440       19.7          2.24      10.4    2.92    1.25       0.184
typed_array_read        1.00      8.74     8.77   1.65     5.82    n/a   0.794       0.172        6.55         1.20       5.62   1.25    1.70       0.0949
typed_array_write       1.00     17.3     17.6    3.83    20.1     n/a   1.19        0.418        9.47         2.11      26.4    2.48    2.98       0.0598
arguments_read          1.00     26.0     25.0    1.35    12.3     n/a   1.10        0.117        9.94         0.853       n/a   1.85    1.36       0.172
arguments_strict_read   1.00     24.2     26.1    1.48    12.3     n/a   1.26        0.116        7.60         0.865       n/a   1.57    1.29       0.172
global_read             1.00     13.9     13.7    1.54     6.67    n/a   0.833       0.249        4.92         0.767      8.76   2.29    1.47       0.0587
global_write            1.00     32.8     30.8    2.04    17.1     n/a   0.884       0.792        9.15         0.865     18.3    1.87    1.99       0.106
global_write_strict     1.00     42.4     38.8    2.01    15.4     n/a   0.894       0.771        8.76         0.878     17.5    1.82    1.99       0.103
local_destruct          1.00     10.3     10.3    1.52    24.4     n/a   1.45        1.10        15.5          1.69      46.3    2.26    2.21       0.0859
global_destruct         1.00     11.4     11.5    1.07    20.6     n/a   1.00        0.960       10.6          1.16      13.3    1.69    2.06       0.128
global_destruct_strict  1.00     12.7     12.0    1.30    21.7     n/a   0.926       0.893        9.90         1.08      18.1    1.86    1.96       0.126
global_func_call        1.00      9.26     8.84   1.94     6.94    n/a   0.514       0.0887       8.36         0.788      6.68   1.75    2.08       0.0132
func_call               1.00      9.04     9.30   2.30     8.43    n/a   0.550       0.822       10.4          0.994      6.67   2.10    2.37       0.0192
func_closure_call       1.00     10.1     10.3    3.03    11.9     n/a   3.56        1.05        11.8          1.27       8.13   2.48    2.58       0.401
int_arith               1.00     17.3     17.5    1.70    14.5     n/a   0.889       0.312        6.56         0.854      9.25   2.04    2.15       0.0732
float_arith             1.00     18.3     18.4    1.27     6.04    n/a   0.665       0.199        4.71         1.27       9.31   1.97    2.64       0.102
map_set_string          1.00      4.21     4.28   1.00     5.27    n/a   1.21        1.01         5.27         1.43       4.91   1.35    0.579      0.213
map_set_int             1.00      4.14     4.16   1.15     6.13    n/a   1.23        0.956        4.70         1.03      69.7    1.17    0.858      0.241
map_set_bigint          1.00      4.32     4.37   1.68      n/a    n/a   1.27        0.902        5.72         0.974     91.9    0.859   1.13       0.774
map_delete              1.00      3.51     3.55   0.819    5.34    n/a   1.04        0.842        4.03         1.20        n/a   0.983   0.453      0.201
weak_map_set            1.00   1884     3655     37.5      3.32    n/a   1.17        1.75         3.73         0.916       n/a   0.796   0.679      0.324
weak_map_delete         1.00     37.9     40.1    1.13     4.54    n/a   1.71        1.55         4.06         0.744       n/a   0.919   0.695      0.295
array_for               1.00     13.4     13.2    1.55     7.61    n/a   0.810       0.279        5.91         0.852      8.68   2.07    2.35       0.190
array_for_in            1.00     15.9     16.2    2.20     6.45    n/a   0.525       0.567       11.3          1.72       7.83   2.19    0.950      0.769
array_for_of            1.00      7.55     7.34   1.03     6.38    n/a   0.474       0.339       12.0          1.02       5.87   1.67    2.87       0.356
math_min                1.00      7.58     7.64   1.70     5.25    n/a   0.955       0.103        5.86         1.10       5.89   1.11    1.16       0.0193
regexp_ascii            1.00      8.88     9.02   1.73     4.08    n/a   1.05        1.04         3.54         1.33       9.71   1.08    0.442      0.289
regexp_utf16            1.00      8.49     9.40   2.02     3.83    n/a   1.18        1.13         3.46         1.51      10.2    1.23    0.431      0.277
regexp_replace          1.00      7.53     7.55   2.33     3.93    n/a   1.28        1.07         5.85         2.09      41.5    4.96    0.653      0.502
string_length           1.00     21.1     21.2    1.12     6.49    n/a   0.582       0.192        8.12         0.620      6.76   1.67    1.66       0.137
string_build1           1.00     11.2     11.3    4.21    18.4     n/a   2.03        1.95         5.35         1.44      16.0    1.79    1.60       0.329
string_build1x          1.00     10.7     11.0    3.95    18.0     n/a   3.91        1.91         5.05         1.35      15.4    1.72    1.53       0.323
string_build2c          1.00     10.1     10.1    3.80    28.0     n/a   1.82        1.86         4.79         1.28      16.2    1.87    1.39       0.304
string_build2           1.00     11.0     11.2    4.40    18.5     n/a   3.97        1.98        13.4          1.68      17.2    5.63    1.57       0.326
string_build3           1.00     11.7     12.2    3.20    17.0     n/a   3.60        3.43        13.1          3.43      15.4    3.53    1.56       0.299
string_build4           1.00      3.06     3.14   1.19     5.09    n/a   1.07        0.511        3.90         1.28       4.57   1.48    0.426      0.0868
string_build_large1     1.00     10.9     11.1    3.93   827       n/a   1.76        2.05        13.6          1.19     157      4.19    1.28       0.836
string_build_large2     1.00      8.73     8.88   2.11   659       n/a   2.55        2.20        11.3          3.40     127      3.50    1.19       0.673
string_concat           1.00      7.47     7.66   7.45     8.33    n/a   7.55        7.62         9.54         2.41      15.9    2.68    0.833      0.750
string_array_join       1.00      9.20     7.08   2.28     3.08    n/a   3.78        3.72         8.58         1.42       7.68   2.60    1.04       0.977
string_template         1.00      4.14     4.08   7.45     8.92    n/a   2.24        3.25         8.71         1.78      16.2    2.06    1.43       1.13
int_to_string           1.00      6.08     6.16   2.16     5.67    n/a   2.04        1.60         7.28         1.78       7.50   1.72    1.02       0.350
int_toString            1.00      7.25     7.32   2.04     5.61    n/a   1.57        1.28         9.85         1.48       7.67   1.74    1.19       0.342
float_to_string         1.00      3.52     3.44   1.85     1.84    n/a   1.39        1.20         6.35         1.10       6.67   3.11    0.952      0.636
float_toString          1.00      3.18     3.21   1.77     2.13    n/a   1.10        0.929        7.44         0.985      6.87   2.84    0.910      0.638
float_toFixed           1.00      7.66     7.75   2.13     2.24    n/a   1.02        0.846        3.55         0.972      3.50   0.938   1.15       0.886
float_toPrecision       1.00      2.89     2.87   7.51     2.67    n/a   1.00        0.836        3.88         1.16       3.78   1.12    0.864      0.618
float_toExponential     1.00      2.83     2.81   7.74     2.78    n/a   1.09        0.897        3.88         1.16       3.80   1.15    0.881      0.617
string_to_int           1.00     31.7     25.7    7.24     8.06    n/a   2.07        0.185       20.1          6.42      21.0    7.53    1.92       0.519
string_to_float         1.00     11.2     14.8    4.51     6.53    n/a   2.62        0.319       16.9          8.54      16.2    6.43    2.80       2.03
bigint32_arith          1.00     23.0     22.9   14.2     21.2     n/a   0.829       0.173       10.8          3.99      12.1    2.15    2.44       2.55
bigint64_arith          1.00      7.84     9.32   5.39     8.76    n/a   0.357       0.0740       5.24         1.94       7.09   1.15    0.949      0.859
bigint256_arith         1.00      3.96     4.16   2.42     3.68    n/a   1.52        1.19         4.23         2.01       5.77   1.16    0.695      0.438
Geomean                 1.00     11.3     11.6    2.34     9.19    n/a   1.15        0.669        7.50         1.36      11.8    2.00    1.36       0.263
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                                  go-quickjs  modernc.org/                     QuickJS   v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati   otto  go-quickjs  JIT         quickjs       BeastJS  QJS       (C)       --jitless  v8go
empty_loop              ns      2.49      41.8       45.7      4.71      21.5   n/a      1.33        1.39        14.4          2.35     20.7       4.17     5.69      0.537
empty_down_loop         ns      2.40      39.4       43.7      4.63      24.8   n/a      1.05        1.36        13.6          2.28     19.9       4.09     5.08      0.532
empty_down_loop2        ns      2.48      46.8       48.0      4.30      23.9   n/a      4.30        1.36        18.7          3.62     33.1       5.40     6.74      0.536
empty_do_loop           ns      2.50      45.0       45.5      4.48      26.1   n/a      1.04        2.19        17.2          2.31     23.0       7.38     9.98      0.637
date_now                ns     37.2      121        121       35.8       81.4   n/a     37.2        35.1         96.6         40.1     149        22.5     30.4      24.0
date_parse              µs      1.45       3.40       3.41     2.19        n/a  n/a      2.91        2.85        10.8          1.54      8.53      3.05     4.08      3.82
prop_read               ns     12.3      210        228       21.6      155     n/a      9.56        3.01        86.1         12.1     122        27.1     21.1       1.13
prop_write              ns      8.90     148        145        9.66      98.9   n/a      5.98        2.16        64.0          8.90     97.8      16.9     16.8       0.553
prop_update             ns     15.0      281        276       29.4      178     n/a      8.35        1.59       102           19.0     212        27.5     40.7       1.60
prop_create             ns    272       2706       3058      670       3892     n/a    580         822         2478          367      2745       552      228        94.7
prop_clone              ns    139       3755       3743      192       1538     n/a    105         116         2790          388      2356       766       27.2      20.9
prop_delete             ns    449       5631       5582     1160      12614     n/a    693         631         4501          906      3702      1134      529       411
array_read              ns     29.1      394        401       52.8      231     n/a     21.9         7.47       168           24.8     289        61.9     75.5       4.66
array_write             ns     20.1      231        232       24.5      213     n/a     13.8         7.12       134           21.7     613        31.9     61.6       1.39
array_update            ns     31.9      494        568       78.5      309     n/a     15.5        11.9        202           59.7     641        74.1    150         4.36
array_prop_create       µs      8.40     137        128       23.0       46.8   n/a      8.66        6.11        31.1          8.64     94.2      12.1     14.5       2.38
array_slice             ns    734      37041      42846     2895      12142     n/a   2539        2523        56503         1235     26722     10306      127       110
array_length_read       ns     11.5      181        181       17.5       98.9   n/a     10.2         2.85        89.8         11.9     124        28.3     23.8       3.00
array_length_decr       µs      7.29     117        114       58.2       60.6   n/a      7.30        5.95       112           14.2      84.5      21.9     26.6      19.1
array_hole_length_decr  µs     15.5      124        134       62.5      107     n/a      7.21        5.86       149           44.4     139        44.3     25.8      17.1
array_push              µs      9.20      89.3       96.3     12.8       68.2   n/a      6.51        2.88        49.2          7.00     63.1      11.1      7.43      0.935
array_pop               µs      6.50      74.2       75.4     28.6       80.0   n/a      9.31        2.86       128           14.6      67.6      19.0      8.16      1.20
typed_array_read        ns     50.0      437        438       82.5      291     n/a     39.7         8.60       327           60.2     281        62.6     85.0       4.74
typed_array_write       ns     23.5      406        413       89.9      472     n/a     27.9         9.81       222           49.5     619        58.2     69.9       1.40
arguments_read          ns    150       3908       3752      203       1840     n/a    165          17.6       1493          128          n/a    278      204        25.9
arguments_strict_read   ns    149       3589       3876      220       1821     n/a    187          17.2       1129          129          n/a    234      192        25.6
global_read             ns     11.8      164        162       18.1       78.9   n/a      9.85        2.95        58.2          9.06    104        27.1     17.4       0.694
global_write            ns      7.59     249        234       15.5      130     n/a      6.71        6.01        69.5          6.57    139        14.2     15.1       0.805
global_write_strict     ns      7.84     332        304       15.8      121     n/a      7.01        6.05        68.7          6.88    137        14.3     15.6       0.808
local_destruct          ns     82.3      847        851      125       2007     n/a    119          90.8       1274          139      3814       186      182         7.08
global_destruct         ns    100       1145       1153      107       2065     n/a    100          96.0       1064          116      1326       169      206        12.8
global_destruct_strict  ns    109       1390       1316      142       2377     n/a    101          97.7       1083          118      1981       203      215        13.7
global_func_call        ns     33.9      314        300       65.8      235     n/a     17.4         3.01       284           26.7     226        59.4     70.4       0.448
func_call               ns     27.0      244        251       62.2      228     n/a     14.8        22.2        281           26.8     180        56.8     64.1       0.518
func_closure_call       ns     23.9      241        246       72.2      285     n/a     84.9        25.1        282           30.3     194        59.3     61.6       9.56
int_arith               µs      4.59      79.3       80.5      7.81      66.5   n/a      4.08        1.44        30.1          3.92     42.5       9.37     9.86      0.336
float_arith             µs      7.37     135        135        9.34      44.5   n/a      4.90        1.46        34.7          9.34     68.6      14.5     19.5       0.751
map_set_string          µs     98.7      415        422       99.1      520     n/a    119          99.9        520          141       485       134       57.2      21.0
map_set_int             µs     66.0      273        275       76.0      405     n/a     81.1        63.1        310           68.3    4600        76.9     56.6      15.9
map_set_bigint          µs     98.8      426        432      166           n/a  n/a    126          89.1        565           96.3    9081        84.9    112        76.4
map_delete              µs    131        459        464      107        698     n/a    137         110          527          158          n/a    129       59.3      26.3
weak_map_set            µs     57.5   108400     210272     2155        191     n/a     67.1       101          215           52.7        n/a     45.8     39.1      18.6
weak_map_delete         µs    119       4532       4794      135        542     n/a    204         185          485           88.9        n/a    110       83.0      35.2
array_for               ns    537       7183       7095      833       4082     n/a    434         150         3172          457      4659      1109     1263       102
array_for_in            µs      1.56      24.8       25.2      3.43      10.0   n/a      0.817       0.883       17.5          2.67     12.2       3.40     1.48      1.20
array_for_of            ns    818       6177       6008      839       5225     n/a    388         277         9843          833      4800      1366     2352       292
math_min                µs     14.3      109        109       24.4       75.2   n/a     13.7         1.47        83.9         15.7      84.3      15.9     16.6       0.276
regexp_ascii            µs    104        923        938      179        424     n/a    109         108          367          139      1010       113       45.9      30.0
regexp_utf16            µs    110        935       1035      222        421     n/a    130         124          382          166      1120       135       47.5      30.5
regexp_replace          µs    121        909        912      282        475     n/a    155         129          707          252      5016       599       78.8      60.6
string_length           ns     16.1      339        341       17.9      104     n/a      9.35        3.08       130            9.96    108        26.8     26.6       2.21
string_build1           µs      6.83      76.2       77.2     28.8      126     n/a     13.9        13.3         36.6          9.82    109        12.2     10.9       2.25
string_build1x          µs      7.04      75.5       77.6     27.8      127     n/a     27.6        13.5         35.6          9.48    108        12.1     10.8       2.28
string_build2c          µs      7.53      75.9       76.0     28.6      211     n/a     13.7        14.0         36.1          9.62    122        14.1     10.5       2.29
string_build2           µs      6.85      75.5       76.9     30.1      127     n/a     27.2        13.5         91.4         11.5     117        38.5     10.7       2.23
string_build3           µs      7.54      88.3       92.2     24.1      128     n/a     27.2        25.9         99.0         25.9     116        26.6     11.8       2.25
string_build4           µs     26.8       82.0       84.1     31.8      137     n/a     28.6        13.7        105           34.3     122        39.6     11.4       2.33
string_build_large1     µs    169       1845       1887      666     140029     n/a    299         347         2299          201     26610       709      217       141
string_build_large2     µs    216       1886       1917      455     142371     n/a    551         474         2441          735     27370       756      256       145
string_concat           ns    224       1673       1716     1667       1865     n/a   1691        1705         2137          539      3563       600      186       168
string_array_join       ns    232       2134       1642      530        716     n/a    876         863         1991          329      1781       603      241       227
string_template         ns    171        709        698     1276       1527     n/a    384         557         1492          305      2780       352      245       193
int_to_string           ns     37.4      227        230       80.7      212     n/a     76.4        59.8        272           66.3     280        64.3     38.2      13.1
int_toString            ns     49.4      358        362      101        278     n/a     77.6        63.2        487           73.0     379        86.2     58.7      16.9
float_to_string         ns    133        470        459      247        245     n/a    185         159          847          147       890       414      127        84.8
float_toString          ns    147        467        472      261        313     n/a    162         137         1094          145      1011       418      134        93.9
float_toFixed           ns    203       1554       1574      433        454     n/a    207         172          721          197       711       190      234       180
float_toPrecision       ns    202        583        581     1519        539     n/a    203         169          785          235       764       226      175       125
float_toExponential     ns    200        567        563     1548        556     n/a    217         180          777          232       760       231      176       123
string_to_int           ns      7.56     240        195       54.8       60.9   n/a     15.7         1.40       152           48.6     159        57.0     14.5       3.93
string_to_float         ns     11.0      123        163       49.8       72.0   n/a     28.9         3.52       186           94.2     178        70.9     30.9      22.4
bigint32_arith          µs      8.12     186        185      115        172     n/a      6.73        1.41        87.6         32.4      98.5      17.5     19.8      20.7
bigint64_arith          µs     24.1      189        224      130        211     n/a      8.60        1.78       126           46.6     171        27.8     22.8      20.7
bigint256_arith         µs     50.7      200        211      122        187     n/a     76.8        60.4        214          102       292        58.9     35.2      22.2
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
| date | 2026-12-01T20:47:56+09:00 | 2026-12-01T20:51:42+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.3.0-alpha.0.20261201113140-a3187ad00cd3 | v0.3.0-alpha.0.20261201113140-a3187ad00cd3 |
| github.com/dop251/goja | v0.0.0-20261127213540-516d13cfa287 | v0.0.0-20261127213540-516d13cfa287 |
| github.com/grafana/sobek | v0.0.0-20261125131616-0e687e3d4abf | v0.0.0-20261125131616-0e687e3d4abf |
| github.com/MoeForge/moejs | v0.1.1 | v0.1.1 |
| github.com/nooga/paserati | v0.10.1 | v0.10.1 |
| github.com/robertkrimen/otto | v0.5.1 | v0.5.1 |
| github.com/go-quickjs/go-quickjs | v0.46.0 | v0.46.0 |
| modernc.org/quickjs | v0.27.0 | v0.27.0 |
| github.com/liustack/beastjs | v0.33.10 | v0.33.10 |
| github.com/fastschema/qjs | v0.0.6 | v0.0.6 |
| github.com/bellard/quickjs | v0.0.0-20260604125329-3d5e064e9dd6 | v0.0.0-20260604125329-3d5e064e9dd6 |
| github.com/tommie/v8go | v0.44.0 | v0.44.0 |
| rounds | 1 | 1 |
| benchtime | 1s | 200ms |
| load-start | 4.71 7.07 6.87 | 3.79 5.53 6.26 |
| load-end | 3.79 5.53 6.26 | 3.41 4.93 5.79 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
