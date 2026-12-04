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
Richards      1.00    6.98   6.75  1.14    6.33     41.1   1.03        0.195        5.74         1.11      5.72   1.70    1.31       0.0361
DeltaBlue     1.00    7.56   7.61  1.55    7.21     62.5   1.24        0.217        7.41         1.57      6.68   2.08    1.52       0.0181
Encrypt       1.00   13.0   12.8   1.52    5.59     53.1   0.883       0.198        7.11         1.15       n/a   1.87    1.61       0.0388
Decrypt       1.00   13.2   16.2   1.59    5.86     58.0   0.929       0.207        7.52         1.18       n/a   1.96    1.77       0.0370
RayTrace      1.00   14.6   14.7   1.87   12.3      58.2   1.19        0.395        9.60         1.64     11.4    2.33    1.27       0.0416
Earley        1.00    7.14   8.68  1.22    5.07     40.3   1.06        0.674        5.79         1.24       n/a   1.66    0.702      0.0441
Boyer         1.00    8.73   8.69  1.11    6.82     49.8   0.821       0.409        7.14         0.929      n/a   1.68    0.856      0.0588
RegExp        1.00   20.0   17.9   1.86    9.67       n/a  1.34        0.949       17.6          1.92     44.5   11.0     0.931      0.331
Splay         1.00    7.56   6.53  1.07    3.99     30.1   0.931       0.699        4.37         0.842     4.71   1.39    0.756      0.135
NavierStokes  1.00   16.0   15.2   1.05    5.60     68.1   0.756       0.190        5.30         0.960    10.6    1.79    1.94       0.114
Geomean       1.00   10.7   10.8   1.37    6.51     49.8   1.00        0.345        7.19         1.21      9.93   2.17    1.19       0.0591
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                                     go-quickjs  modernc.org/                    QuickJS  v8go
Benchmark     Unit  Ekuma   goja    Sobek    moejs   Paserati  otto      go-quickjs  JIT         quickjs       BeastJS  QJS      (C)      --jitless  v8go
Richards      ms      1.44    10.0     9.72    1.64     9.11      59.2     1.48        0.281        8.26         1.60      8.22     2.44    1.88       0.0520
DeltaBlue     ms      2.02    15.2    15.3     3.13    14.5      126       2.50        0.437       14.9          3.16     13.5      4.20    3.07       0.0365
Encrypt       ms      2.01    26.0    25.7     3.05    11.2      107       1.77        0.398       14.3          2.30       n/a     3.75    3.23       0.0778
Decrypt       ms     35.6    468     576      56.7    209       2065      33.1         7.36       268           42.0        n/a    69.7    62.9        1.32
RayTrace      ms      8.90   130     131      16.6    110        518      10.6         3.51        85.4         14.6     101       20.7    11.3        0.370
Earley        ms      2.41    17.2    20.9     2.94    12.2       96.9     2.55        1.62        13.9          2.97       n/a     3.99    1.69       0.106
Boyer         ms     35.9    314     312      39.8    245       1789      29.5        14.7        257           33.4        n/a    60.3    30.8        2.11
RegExp        ms     13.1    261     234      24.2    126           n/a   17.4        12.4        230           25.0     581      144      12.2        4.32
Splay         µs    851     6433    5556     909     3394      25597     792         595         3720          716      4005     1181     643        115
NavierStokes  ms     26.3    420     400      27.7    147       1790      19.9         4.99       139           25.2     278       47.2    51.1        3.00
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                                     go-quickjs  modernc.org/                   QuickJS  v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  go-quickjs  JIT         quickjs       BeastJS  QJS     (C)      --jitless  v8go
empty_loop              1.00     16.9     17.2    1.88     8.67    n/a   0.630       0.625        6.22          1.01      8.66   1.76    2.55       0.238
empty_down_loop         1.00     16.6     18.1    1.95    10.6     n/a   0.444       0.587        5.84          0.972     9.05   1.78    2.16       0.229
empty_down_loop2        1.00     19.1     18.3    1.65     9.27    n/a   1.69        0.562        8.05          1.39     12.7    2.06    2.41       0.226
empty_do_loop           1.00     18.5     19.1    1.97    11.3     n/a   0.452       0.608        7.04          0.963     8.35   2.26    2.15       0.226
date_now                1.00      3.25     3.31   0.997    2.18    n/a   1.05        0.959        2.58          1.11      4.27   0.634   0.823      0.657
date_parse              1.00      2.49     2.14   1.36      n/a    n/a   1.73        1.73         6.63          0.926     5.12   1.99    2.67       2.35
prop_read               1.00     15.0     16.5    1.46    10.1     n/a   0.773       0.238        6.78          0.973     9.61   2.29    1.95       0.0910
prop_write              1.00     16.2     16.6    1.11    11.1     n/a   0.723       0.210        6.51          0.987    11.0    1.86    1.91       0.0616
prop_update             1.00     20.3     19.3    2.05    11.9     n/a   0.472       0.108        6.85          1.34     14.0    1.84    2.67       0.120
prop_create             1.00      7.21     7.35   1.57     8.65    n/a   1.41        0.936        4.47          1.03      7.47   1.52    0.615      0.247
prop_clone              1.00     27.0     26.9    1.53    12.7     n/a   0.911       0.882       20.1           2.78     16.4    5.66    0.194      0.152
prop_delete             1.00     11.4     11.1    2.50    16.6     n/a   1.32        1.23         8.69          1.74      7.23   2.33    1.02       0.887
array_read              1.00     13.8     14.7    1.81     8.34    n/a   0.780       0.263        5.89          0.875    10.1    2.23    2.53       0.163
array_write             1.00     11.6     11.3    1.21    10.4     n/a   0.667       0.343        6.49          1.09     29.3    1.51    3.01       0.0646
array_update            1.00     16.5     18.8    2.61     9.73    n/a   0.496       0.371        6.39          1.72     18.3    1.98    4.44       0.104
array_prop_create       1.00     16.9     17.3    3.24     6.66    n/a   1.14        0.882        3.81          1.21     12.8    1.68    2.03       0.304
array_slice             1.00     53.6     54.0    3.95    55.9     n/a   3.45        3.44        79.4           1.71     45.2   18.7     0.171      0.135
array_length_read       1.00     15.4     16.5    1.55    11.7     n/a   0.876       0.253        6.93          1.00      9.73   2.25    1.84       0.253
array_length_decr       1.00     16.1     16.4    8.32     9.88    n/a   1.08        0.875       21.3           2.16     12.3    3.05    3.76       2.47
array_hole_length_decr  1.00      8.18     8.45   4.16     5.86    n/a   0.431       0.343        8.90          3.18      7.93   2.68    1.49       1.01
array_push              1.00     10.8     10.7    1.86     7.61    n/a   0.990       0.320        5.22          0.875     6.97   1.19    0.777      0.0969
array_pop               1.00     12.3     14.1    4.53    13.1     n/a   1.39        0.457       21.4           2.18      9.88   3.05    1.40       0.282
typed_array_read        1.00      6.95     7.22   1.31     4.77    n/a   0.657       0.137        5.89          1.06      4.83   1.10    1.41       0.0971
typed_array_write       1.00     16.9     19.7    3.75    18.4     n/a   1.01        0.358        8.24          2.22     25.5    2.17    2.64       0.0600
arguments_read          1.00     24.3     24.3    1.45    12.3     n/a   1.09        0.112        9.65          0.831      n/a   1.82    1.37       0.167
arguments_strict_read   1.00     23.4     23.6    1.46    13.5     n/a   1.12        0.113        7.72          0.881      n/a   1.53    1.26       0.212
global_read             1.00     13.5     14.3    1.47     6.58    n/a   0.792       0.253        4.64          0.733     9.12   2.32    1.37       0.0649
global_write            1.00     34.2     33.6    2.08    17.8     n/a   0.915       0.787        9.32          0.858    18.3    1.88    2.02       0.110
global_write_strict     1.00     38.1     42.0    2.26    17.5     n/a   0.952       0.854       10.2           0.900    20.5    1.98    2.07       0.134
local_destruct          1.00     10.3      9.90   1.39    24.0     n/a   1.29        0.981       13.8           1.52     44.6    2.17    2.25       0.0828
global_destruct         1.00     12.1     11.9    1.13    22.2     n/a   0.991       0.995       10.2           1.14     13.1    1.69    1.90       0.123
global_destruct_strict  1.00     13.0     12.7    1.09    21.8     n/a   1.04        1.11        11.0           1.16     13.0    1.66    1.96       0.129
global_func_call        1.00      9.15     9.21   2.07     7.41    n/a   0.541       0.0934      11.2           0.871     7.07   1.80    2.09       0.0137
func_call               1.00     10.8     23.9    2.96    10.0     n/a   0.617       1.00        12.4           1.25     10.3    2.51    3.27       0.0189
func_closure_call       1.00     10.7     10.8    3.09    12.1     n/a   4.03        1.14        12.6           1.32      8.45   2.73    2.78       0.425
int_arith               1.00     17.2     19.2    2.00     8.13    n/a   0.812       0.307        6.35          0.867     9.09   2.03    2.13       0.0733
float_arith             1.00     18.2     18.1    1.23     5.77    n/a   0.645       0.189        4.54          0.818     7.90   1.63    2.39       0.102
map_set_string          1.00      3.82     3.88   0.897    4.94    n/a   1.09        0.887        4.80          1.28      4.30   1.24    0.527      0.197
map_set_int             1.00      4.16     4.11   1.07     5.89    n/a   1.15        0.883        4.23          0.961    68.0    1.14    0.807      0.200
map_set_bigint          1.00      4.28     4.21   1.45      n/a    n/a   1.04        0.712        4.80          0.834    87.0    0.835   1.09       0.718
map_delete              1.00      3.23     3.10   0.742    4.67    n/a   0.939       0.742        3.52          1.13       n/a   0.893   0.412      0.178
weak_map_set            1.00   3190     3333     33.3      3.50    n/a   1.66        1.90         3.63          0.920      n/a   0.751   0.692      0.296
weak_map_delete         1.00     32.4     46.7    1.11     6.27    n/a   1.77        1.55         5.58          0.740      n/a   0.970   0.672      0.278
array_for               1.00     20.5     14.1    2.29    11.6     n/a   1.30        0.302        6.22          0.925    12.5    2.32    2.59       0.201
array_for_in            1.00     14.1     13.6    2.40    10.8     n/a   0.692       0.459       10.4           1.53      6.71   1.99    0.787      0.755
array_for_of            1.00     10.3      8.64   1.05     7.61    n/a   0.744       0.371       18.6           1.51      6.92   2.01    3.01       0.349
math_min                1.00      7.65     7.92   2.08     6.17    n/a   1.12        0.127        7.74          1.58      8.39   1.11    1.16       0.0195
regexp_ascii            1.00      8.23     8.29   1.54     3.73    n/a   1.19        1.22         3.53          2.30      9.27   1.03    0.421      0.265
regexp_utf16            1.00      8.98     8.86   2.00     3.80    n/a   1.19        1.18         3.59          1.58      9.93   1.21    0.423      0.416
regexp_replace          1.00     31.9     29.8   11.5      3.14    n/a   0.933       0.710        3.90          1.44     29.4    3.50    0.462      0.349
string_length           1.00     32.9     24.8    1.29     7.72    n/a   0.668       0.210       15.9           0.778     8.12   1.95    1.98       0.148
string_build1           1.00     10.7     10.9    4.11    17.8     n/a   2.01        1.88         5.08          1.35     15.5    1.72    1.54       0.316
string_build1x          1.00     10.5     10.6    4.29    35.6     n/a   3.95        1.92         6.01          3.43     17.2    2.11    1.64       0.317
string_build2c          1.00      9.97    11.6    4.09    27.0     n/a   1.80        1.79         4.49          1.39     15.5    1.81    1.32       0.299
string_build2           1.00     10.9     11.0    4.22    19.0     n/a   4.33        1.94        13.0           1.74     17.1    5.41    1.64       0.403
string_build3           1.00     12.9     18.1    3.31    17.4     n/a   6.18        3.70        13.5           4.50     23.9    4.62    1.91       0.308
string_build4           1.00      2.80     2.71   0.995    4.22    n/a   0.904       0.440        3.36          1.10      3.83   1.22    0.339      0.0771
string_build_large1     1.00      8.29     8.34   2.92   713       n/a   1.51        1.89        12.0           1.03    144      3.85    1.23       0.819
string_build_large2     1.00      9.20     9.58   2.06   585       n/a   3.57        2.32        10.8           3.61    124      3.29    1.19       0.691
string_concat           1.00      7.22     7.42   7.73     8.63    n/a   8.12        8.11         9.64          2.38     15.6    2.71    0.826      0.738
string_array_join       1.00      7.39     6.00   2.24     2.78    n/a   3.20        3.86         7.30          1.17      6.41   2.18    0.848      0.875
string_template         1.00      7.75     6.72  11.3     14.8     n/a   6.19        5.07        13.7           2.74     24.9    3.19    4.07       1.72
int_to_string           1.00      5.78     5.81   2.29     5.82    n/a   2.08        1.55         6.96          1.74      7.14   1.61    0.976      0.266
int_toString            1.00      7.34     7.35   2.07     5.54    n/a   1.63        1.29        10.1           1.45      7.64   2.11    0.958      0.349
float_to_string         1.00      3.35     3.58   1.77     1.80    n/a   1.52        1.20         6.05          1.07      6.32   2.92    0.885      0.584
float_toString          1.00      3.22     3.41   1.77     2.11    n/a   1.09        0.948        7.31          1.05      7.12   3.07    0.982      0.666
float_toFixed           1.00      7.86     8.39   2.09     2.23    n/a   1.02        0.794        3.30          0.928     3.54   0.893   1.09       0.900
float_toPrecision       1.00      3.02     2.99   7.87     2.76    n/a   1.07        1.01         3.96          1.18      3.82   1.15    0.895      0.639
float_toExponential     1.00      2.71     2.57   7.73     2.56    n/a   0.979       0.795        3.44          1.04      3.42   1.00    0.778      0.547
string_to_int           1.00     15.4     16.4    6.44     7.24    n/a   1.91        0.185       20.0           6.10     25.8    7.81    1.85       0.464
string_to_float         1.00     11.0     14.5    4.78     6.61    n/a   2.67        0.320       26.6          24.9      24.8    7.00    2.76       2.28
bigint32_arith          1.00     25.7     24.4   14.1     22.1     n/a   0.914       0.175       10.6           4.07     12.3    2.22    2.50       0.322
bigint64_arith          1.00      7.88     6.30   3.67     5.94    n/a   0.261       0.0541       3.79          1.59      5.33   0.897   0.759      0.734
bigint256_arith         1.00      4.01     3.88   1.97     2.91    n/a   1.18        0.922        3.28          1.57      4.68   0.951   0.617      0.400
Geomean                 1.00     11.6     11.9    2.39     9.40    n/a   1.19        0.651        7.50          1.40     11.8    1.97    1.33       0.254
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                                  go-quickjs  modernc.org/                     QuickJS   v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati   otto  go-quickjs  JIT         quickjs       BeastJS  QJS       (C)       --jitless  v8go
empty_loop              ns      2.38      40.3       41.0      4.47      20.7   n/a      1.50        1.49        14.8          2.41     20.6       4.20     6.09      0.567
empty_down_loop         ns      2.40      39.8       43.4      4.67      25.3   n/a      1.06        1.41        14.0          2.33     21.7       4.25     5.17      0.548
empty_down_loop2        ns      2.63      50.1       48.1      4.33      24.4   n/a      4.44        1.48        21.1          3.66     33.5       5.42     6.33      0.595
empty_do_loop           ns      2.40      44.5       45.8      4.73      27.1   n/a      1.09        1.46        16.9          2.31     20.1       5.43     5.17      0.542
date_now                ns     36.6      119        121       36.5       79.7   n/a     38.5        35.1         94.6         40.8     156        23.2     30.1      24.1
date_parse              µs      1.66       4.13       3.54     2.25        n/a  n/a      2.87        2.87        11.0          1.54      8.49      3.29     4.43      3.89
prop_read               ns     12.7      191        210       18.6      129     n/a      9.83        3.03        86.3         12.4     122        29.1     24.8       1.16
prop_write              ns      9.21     149        153       10.3      102     n/a      6.67        1.94        60.0          9.09    102        17.1     17.6       0.568
prop_update             ns     15.5      314        300       31.8      185     n/a      7.32        1.68       106           20.8     217        28.6     41.4       1.86
prop_create             ns    379       2733       2786      596       3276     n/a    536         355         1692          389      2831       576      233        93.6
prop_clone              ns    139       3747       3729      212       1765     n/a    126         122         2786          386      2267       785       26.9      21.1
prop_delete             ns    504       5765       5620     1261       8349     n/a    668         621         4383          877      3645      1175      514       447
array_read              ns     29.1      401        427       52.5      242     n/a     22.6         7.63       171           25.4     292        64.8     73.6       4.74
array_write             ns     21.1      245        238       25.6      220     n/a     14.1         7.23       137           23.1     618        32.0     63.5       1.36
array_update            ns     32.7      539        615       85.2      318     n/a     16.2        12.1        209           56.2     599        64.7    145         3.41
array_prop_create       µs      7.18     121        124       23.2       47.8   n/a      8.19        6.34        27.4          8.72     92.2      12.0     14.6       2.18
array_slice             ns    736      39488      39766     2909      41117     n/a   2542        2536        58464         1262     33257     13757      126        99.2
array_length_read       ns     11.8      182        195       18.4      139     n/a     10.4         2.99        82.1         11.9     115        26.6     21.7       2.99
array_length_decr       µs      7.09     114        116       59.0       70.1   n/a      7.63        6.21       151           15.3      87.6      21.6     26.7      17.5
array_hole_length_decr  µs     17.5      143        148       72.9      103     n/a      7.57        6.01       156           55.8     139        47.0     26.1      17.8
array_push              µs      9.88     106        106       18.4       75.2   n/a      9.77        3.16        51.5          8.65     68.8      11.8      7.67      0.957
array_pop               µs      6.84      84.0       96.1     31.0       89.4   n/a      9.52        3.12       146           14.9      67.6      20.8      9.56      1.93
typed_array_read        ns     59.7      415        432       78.2      285     n/a     39.2         8.16       352           63.6     288        65.5     84.5       5.80
typed_array_write       ns     25.8      434        506       96.5      473     n/a     26.1         9.23       212           57.1     656        55.9     68.0       1.54
arguments_read          ns    154       3739       3744      223       1893     n/a    168          17.3       1486          128          n/a    281      211        25.7
arguments_strict_read   ns    153       3588       3612      224       2067     n/a    171          17.3       1182          135          n/a    234      193        32.5
global_read             ns     12.2      166        174       18.0       80.6   n/a      9.69        3.10        56.8          8.97    112        28.4     16.7       0.794
global_write            ns      7.70     263        259       16.0      137     n/a      7.05        6.06        71.8          6.61    141        14.5     15.5       0.846
global_write_strict     ns      7.57     288        318       17.1      133     n/a      7.21        6.46        77.2          6.81    155        15.0     15.7       1.02
local_destruct          ns     86.8      898        859      121       2085     n/a    112          85.2       1202          132      3870       188      196         7.19
global_destruct         ns    107       1291       1273      121       2370     n/a    106         106         1088          122      1397       181      203        13.1
global_destruct_strict  ns    102       1320       1297      111       2220     n/a    106         113         1116          119      1327       169      200        13.2
global_func_call        ns     32.5      297        300       67.4      241     n/a     17.6         3.04       365           28.3     230        58.6     68.0       0.446
func_call               ns     24.4      264        583       72.5      245     n/a     15.1        24.5        304           30.6     251        61.4     79.9       0.463
func_closure_call       ns     23.0      245        249       71.1      279     n/a     92.7        26.2        289           30.5     194        62.7     63.9       9.78
int_arith               µs      4.66      80.4       89.5      9.32      37.9   n/a      3.79        1.43        29.6          4.04     42.4       9.47     9.91      0.342
float_arith             µs      7.68     140        139        9.47      44.3   n/a      4.96        1.45        34.9          6.29     60.7      12.5     18.4       0.786
map_set_string          µs    108        413        419       96.9      533     n/a    118          95.8        519          139       464       134       56.9      21.3
map_set_int             µs     69.9      291        287       74.5      412     n/a     80.5        61.7        295           67.1    4753        79.5     56.4      14.0
map_set_bigint          µs    101        431        424      146           n/a  n/a    105          71.7        483           83.9    8757        84.1    110        72.3
map_delete              µs    146        471        451      108        680     n/a    137         108          513          165          n/a    130       60.0      25.9
weak_map_set            µs     61.9   197323     206147     2058        217     n/a    102         117          224           56.9        n/a     46.5     42.8      18.3
weak_map_delete         µs    126       4090       5895      140        790     n/a    224         195          704           93.3        n/a    122       84.8      35.0
array_for               ns    539      11061       7625     1234       6254     n/a    699         163         3354          498      6715      1251     1395       109
array_for_in            µs      1.92      27.0       26.0      4.61      20.8   n/a      1.33        0.881       20.0          2.93     12.9       3.83     1.51      1.45
array_for_of            ns    823       8500       7113      862       6264     n/a    613         306        15326         1245      5699      1657     2478       287
math_min                µs     15.0      114        118       31.0       92.3   n/a     16.8         1.90       116           23.7     126        16.6     17.4       0.292
regexp_ascii            µs    115        945        952      177        428     n/a    137         140          405          264      1064       118       48.4      30.4
regexp_utf16            µs    110        991        977      221        419     n/a    131         130          396          174      1096       133       46.7      45.9
regexp_replace          µs    176       5601       5232     2020        552     n/a    164         125          686          252      5167       615       81.2      61.4
string_length           ns     14.2      466        351       18.3      110     n/a      9.47        2.97       226           11.0     115        27.7     28.1       2.10
string_build1           µs      7.19      76.8       78.6     29.5      128     n/a     14.5        13.5         36.5          9.72    111        12.4     11.1       2.27
string_build1x          µs      7.54      79.3       79.9     32.3      268     n/a     29.8        14.4         45.3         25.8     130        15.9     12.4       2.39
string_build2c          µs      8.22      82.0       95.7     33.6      222     n/a     14.8        14.7         37.0         11.4     127        14.9     10.9       2.46
string_build2           µs      6.98      75.9       77.0     29.4      133     n/a     30.2        13.5         90.5         12.2     119        37.7     11.4       2.81
string_build3           µs      7.41      95.5      134       24.5      129     n/a     45.8        27.4         99.9         33.3     177        34.2     14.2       2.28
string_build4           µs     31.9       89.3       86.4     31.8      135     n/a     28.9        14.1        107           35.0     122        38.9     10.8       2.46
string_build_large1     µs    188       1562       1572      551     134373     n/a    284         355         2254          195     27080       726      231       154
string_build_large2     µs    234       2157       2247      483     137099     n/a    838         544         2525          847     29016       772      279       162
string_concat           ns    232       1677       1722     1796       2003     n/a   1886        1883         2239          552      3631       630      192       171
string_array_join       ns    283       2095       1699      635        788     n/a    906        1094         2068          332      1816       618      240       248
string_template         ns    117        909        788     1327       1740     n/a    726         595         1608          322      2920       374      478       202
int_to_string           ns     39.1      226        227       89.5      228     n/a     81.4        60.5        272           68.1     279        63.0     38.1      10.4
int_toString            ns     51.9      381        382      107        287     n/a     84.5        67.0        523           75.4     396       110       49.7      18.1
float_to_string         ns    149        499        533      264        268     n/a    227         179          901          159       942       435      132        87.1
float_toString          ns    151        486        513      266        318     n/a    165         143         1101          159      1073       462      148       100
float_toFixed           ns    216       1694       1809      450        481     n/a    219         171          712          200       763       192      235       194
float_toPrecision       ns    196        592        587     1542        541     n/a    210         198          775          232       749       225      175       125
float_toExponential     ns    228        619        587     1765        584     n/a    224         182          785          238       781       229      178       125
string_to_int           ns      7.98     123        131       51.4       57.8   n/a     15.2         1.47       159           48.7     206        62.3     14.8       3.71
string_to_float         ns     11.5      127        167       55.2       76.2   n/a     30.8         3.69       307          287       286        80.8     31.9      26.3
bigint32_arith          µs      8.26     212        201      117        183     n/a      7.55        1.44        87.6         33.6     102        18.4     20.7       2.66
bigint64_arith          µs     30.1      237        190      111        179     n/a      7.85        1.63       114           47.8     161        27.0     22.9      22.1
bigint256_arith         µs     65.3      262        254      128        190     n/a     77.4        60.2        214          103       306        62.1     40.3      26.2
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
| date | 2026-12-05T01:08:37+09:00 | 2026-12-05T01:12:25+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.4.0-alpha.0.20261204155528-b1a2820c68ab | v0.4.0-alpha.0.20261204155528-b1a2820c68ab |
| github.com/dop251/goja | v0.0.0-20261203221755-2444fb574d84 | v0.0.0-20261203221755-2444fb574d84 |
| github.com/grafana/sobek | v0.0.0-20261125131616-0e687e3d4abf | v0.0.0-20261125131616-0e687e3d4abf |
| github.com/MoeForge/moejs | v0.1.1 | v0.1.1 |
| github.com/nooga/paserati | v0.10.1 | v0.10.1 |
| github.com/robertkrimen/otto | v0.5.1 | v0.5.1 |
| github.com/go-quickjs/go-quickjs | v0.46.0 | v0.46.0 |
| modernc.org/quickjs | v0.27.0 | v0.27.0 |
| github.com/liustack/beastjs | v0.35.0 | v0.35.0 |
| github.com/fastschema/qjs | v0.0.6 | v0.0.6 |
| github.com/bellard/quickjs | v0.0.0-20260604125329-3d5e064e9dd6 | v0.0.0-20260604125329-3d5e064e9dd6 |
| github.com/tommie/v8go | v0.44.0 | v0.44.0 |
| rounds | 1 | 1 |
| benchtime | 1s | 200ms |
| load-start | 8.72 7.89 7.56 | 6.21 7.24 7.37 |
| load-end | 6.21 7.24 7.37 | 7.44 7.84 7.51 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
