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
                                                 modernc.org/                  QuickJS  v8go
Benchmark     Ekuma  goja   Sobek  moejs  otto   quickjs       BeastJS  QJS    (C)      --jitless  v8go
Richards      1.00    6.59   6.15  1.00   34.9    4.75         0.901     4.64  1.39     1.03       0.0303
DeltaBlue     1.00    5.50   5.96  1.25   45.5    5.57         1.20      5.08  1.58     1.17       0.0136
Encrypt       1.00   10.2   10.1   1.21   46.0    6.05         1.05       n/a  1.55     1.32       0.0304
Decrypt       1.00   10.2   10.1   1.21   43.8    5.77         1.02       n/a  1.62     1.36       0.0284
RayTrace      1.00    9.97   9.97  1.10   33.7    5.93         1.02      7.54  1.57     0.854      0.0283
Earley        1.00    6.70   6.77  1.02   36.8    5.78         1.25       n/a  1.64     0.651      0.0418
Boyer         1.00    7.73   8.55  1.02   41.0    5.84         0.720      n/a  1.31     0.725      0.0472
RegExp        1.00   11.2   11.2   1.09     n/a  11.5          1.27     29.0   7.49     0.623      0.219
Splay         1.00    6.79   6.25  0.882  26.4    3.38         0.713     4.12  1.08     0.644      0.114
NavierStokes  1.00   14.7   13.5   1.17   63.7    4.43         0.892     8.62  1.57     2.02       0.113
Geomean       1.00    8.58   8.53  1.09   40.2    5.63         0.984     7.54  1.73     0.966      0.0473
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                              modernc.org/                    QuickJS  v8go
Benchmark     Unit  Ekuma   goja    Sobek   moejs   otto      quickjs       BeastJS  QJS      (C)      --jitless  v8go
Richards      ms      1.63    10.7    10.0    1.63     56.8      7.74         1.47      7.56     2.26    1.68       0.0493
DeltaBlue     ms      2.61    14.3    15.6    3.25    119       14.6          3.14     13.3      4.14    3.05       0.0355
Encrypt       ms      2.41    24.5    24.4    2.92    111       14.5          2.52       n/a     3.73    3.18       0.0730
Decrypt       ms     44.9    458     454     54.2    1967      259           45.6        n/a    72.7    60.9        1.27
RayTrace      ms     12.8    128     128     14.1     431       75.9         13.0      96.5     20.1    10.9        0.362
Earley        ms      2.32    15.5    15.7    2.37     85.3     13.4          2.90       n/a     3.81    1.51       0.0968
Boyer         ms     42.0    325     359     42.9    1724      246           30.3        n/a    55.1    30.5        1.98
RegExp        ms     19.5    217     218     21.1        n/a   224           24.7     565      146      12.1        4.26
Splay         µs    963     6532    6017    849     25366     3254          686      3967     1043     620        110
NavierStokes  ms     27.6    407     373     32.2    1760      122           24.6     238       43.5    55.8        3.12
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                               modernc.org/                  QuickJS  v8go
Benchmark               Ekuma  goja     Sobek    moejs   otto  quickjs       BeastJS  QJS    (C)      --jitless  v8go
empty_loop              1.00     16.7     16.5    1.86   n/a    5.85         0.958     8.54  1.71     2.37       0.225
empty_down_loop         1.00     11.4     11.4    1.33   n/a    4.55         0.745     6.75  1.34     1.82       0.158
empty_down_loop2        1.00     19.2     18.6    1.73   n/a    7.59         1.48     13.6   2.19     2.57       0.219
empty_do_loop           1.00     13.2     13.3    1.32   n/a    4.81         0.712     5.99  1.59     1.54       0.161
date_now                1.00      2.86     2.87   0.850  n/a    2.19         0.979     3.51  0.538    0.778      0.593
date_parse              1.00      2.32     2.30   1.58   n/a    7.32         1.01      5.71  2.08     2.85       2.82
prop_read               1.00     14.5     14.4    1.39   n/a    6.58         0.909     9.47  2.07     1.69       0.0858
prop_write              1.00     23.0     16.5    1.10   n/a    6.71         1.01     11.1   1.90     1.91       0.0622
prop_update             1.00      9.04     8.91   0.956  n/a    3.29         0.669     7.69  0.876    1.29       0.0513
prop_create             1.00      4.93     5.01   1.11   n/a    3.26         0.687     5.14  1.08     0.499      0.253
prop_clone              1.00     20.8     20.2    1.04   n/a   15.1          2.05     11.9   4.07     0.140      0.110
prop_delete             1.00      9.47     9.48   2.03   n/a    7.80         1.60      6.46  1.99     0.907      0.735
array_read              1.00     14.3     14.4    2.02   n/a    6.16         0.907    10.5   2.27     2.71       0.172
array_write             1.00     12.0     11.8    1.25   n/a    7.31         1.14     33.2   1.73     3.32       0.0716
array_update            1.00      5.94     5.02   0.657  n/a    1.71         0.487     5.43  0.590    1.20       0.0294
array_prop_create       1.00     15.7     30.2    3.35   n/a    3.98         1.20     13.6   1.71     1.96       0.273
array_slice             1.00     29.0     28.8    2.04   n/a   44.1          0.965    20.5   7.95     0.0911     0.0661
array_length_read       1.00     15.8     15.8    1.59   n/a    7.19         0.978     9.85  2.27     1.85       0.248
array_length_decr       1.00     17.0     18.1    9.09   n/a   17.5          1.96     11.8   3.02     3.61       2.44
array_hole_length_decr  1.00      8.07     8.14   3.73   n/a   10.0          2.63      8.92  3.19     1.70       1.14
array_push              1.00     10.1     10.3    1.47   n/a    5.65         0.778     7.43  1.33     0.875      0.108
array_pop               1.00     10.2     10.3    3.98   n/a   18.7          1.93      9.99  2.80     1.21       0.173
typed_array_read        1.00      6.83     6.84   1.32   n/a    5.61         1.02      4.74  1.03     1.43       0.0770
typed_array_write       1.00     12.8     12.8    2.94   n/a    7.03         1.64     20.6   1.83     2.20       0.0442
arguments_read          1.00     27.0     27.5    1.61   n/a   10.8          0.939      n/a  2.08     1.54       0.242
arguments_strict_read   1.00     26.7     27.1    1.65   n/a    8.56         0.967      n/a  1.75     1.47       0.172
global_read             1.00     13.9     14.4    1.47   n/a    4.72         0.762     8.65  2.22     1.41       0.0579
global_write            1.00     31.0     29.4    2.20   n/a    8.80         0.857    18.6   1.89     2.00       0.107
global_write_strict     1.00     38.7     39.8    2.35   n/a    9.67         0.919    19.0   1.99     2.10       0.112
local_destruct          1.00      9.51     9.57   1.36   n/a   13.8          1.52     45.6   2.24     2.18       0.0836
global_destruct         1.00     10.9     11.1    1.04   n/a   10.5          1.15     13.1   1.64     1.89       0.125
global_destruct_strict  1.00     12.5     13.1    1.07   n/a   10.7          1.15     12.8   1.66     1.88       0.124
global_func_call        1.00     10.2     10.2    2.25   n/a    9.59         0.928     7.70  2.00     2.47       0.0159
func_call               1.00     10.7     10.6    2.76   n/a   12.1          1.14      8.04  2.53     2.93       0.0192
func_closure_call       1.00     11.2     11.3    3.38   n/a   13.0          1.40      9.05  2.86     2.89       0.446
int_arith               1.00     14.3     14.5    1.49   n/a    5.91         0.810     8.53  1.85     1.82       0.0642
float_arith             1.00     15.6     16.6    1.13   n/a    4.23         0.741     7.14  1.47     2.05       0.0876
map_set_string          1.00      3.87     3.82   0.909  n/a    4.94         1.32      4.46  1.28     0.563      0.209
map_set_int             1.00      3.85     3.76   1.04   n/a    4.26         0.959    65.3   1.09     0.787      0.203
map_set_bigint          1.00      4.23     4.21   1.52   n/a    4.94         0.868    91.5   0.870    1.15       0.738
map_delete              1.00      2.51     2.47   0.610  n/a    2.98         0.898      n/a  0.711    0.311      0.158
weak_map_set            1.00   1848     2267     28.6    n/a    2.93         0.710      n/a  0.618    0.548      0.257
weak_map_delete         1.00     26.7     23.6    1.14   n/a    3.86         0.736      n/a  0.920    0.723      0.291
array_for               1.00     14.4     14.6    1.72   n/a    6.40         0.938     9.55  2.36     5.78       0.193
array_for_in            1.00     12.7     13.1    1.71   n/a    8.43         1.26      5.14  1.43     0.621      0.499
array_for_of            1.00      7.91     7.67   1.07   n/a   12.8          1.04      6.15  1.73     2.93       0.359
math_min                1.00      7.56     7.29   1.62   n/a    5.45         1.08      5.64  1.07     1.13       0.0185
regexp_ascii            1.00      8.97    10.9    1.62   n/a    3.47         1.31      9.44  1.03     0.435      0.279
regexp_utf16            1.00      9.19    10.1    2.15   n/a    3.71         1.60     10.4   1.26     0.464      0.307
regexp_replace          1.00      7.33     7.32   2.30   n/a    5.44         2.06     41.9   5.07     0.655      0.514
string_length           1.00     25.4     25.1    1.36   n/a    9.93         0.747     8.40  2.03     2.03       0.205
string_build1           1.00      6.02     5.97   2.34   n/a    2.90         0.770     8.90  1.00     0.873      0.189
string_build1x          1.00      5.67     5.60   2.18   n/a    2.46         0.629     7.50  0.908    0.819      0.174
string_build2c          1.00      5.73     5.80   2.28   n/a    2.86         0.733    10.2   1.12     0.810      0.174
string_build2           1.00      6.06     5.98   2.31   n/a    7.61         0.879     9.71  3.14     0.900      0.194
string_build3           1.00      6.16     6.10   1.74   n/a    6.97         2.00      8.42  1.91     0.847      0.163
string_build4           1.00      2.43     2.41   1.03   n/a    3.17         1.03      3.78  1.22     0.335      0.0678
string_build_large1     1.00      4.98     4.96   1.78   n/a    7.43         0.627    87.7   2.30     0.718      0.485
string_build_large2     1.00      5.57     5.42   1.31   n/a    6.87         2.03     79.8   2.05     0.707      0.424
string_concat           1.00      5.13     5.13   5.08   n/a    6.93         1.79     11.2   1.95     0.601      0.535
string_array_join       1.00      5.23     5.31   1.98   n/a    7.19         1.10      6.46  2.18     0.863      0.824
string_template         1.00      2.33     2.27   4.38   n/a    4.93         1.03      9.38  1.19     0.802      0.652
int_to_string           1.00      5.86     5.82   2.15   n/a    7.26         1.68      7.65  1.68     1.00       0.282
int_toString            1.00      8.33     8.06   2.36   n/a   11.4          1.65      8.78  1.93     1.10       0.402
float_to_string         1.00      2.52     2.55   1.34   n/a    4.72         0.767     5.12  2.29     0.709      0.474
float_toString          1.00      2.66     2.62   1.48   n/a    6.11         0.819     5.84  2.40     0.786      0.518
float_toFixed           1.00      7.98     7.96   2.23   n/a    3.63         0.998     3.68  1.00     1.23       0.920
float_toPrecision       1.00      2.97     2.81   7.44   n/a    3.77         1.15      3.77  1.11     0.862      0.622
float_toExponential     1.00      2.61     2.75   7.38   n/a    3.64         1.08      3.45  1.05     0.822      0.573
string_to_int           1.00      7.10     7.28   3.20   n/a    9.77         3.09     10.2   3.64     0.910      0.225
string_to_float         1.00      2.97     3.01   1.01   n/a    3.63         1.80      3.52  1.40     0.602      0.402
bigint32_arith          1.00     19.7     19.6   12.3    n/a    9.43         3.45     13.4   1.91     2.18       0.420
bigint64_arith          1.00      7.45     7.51   4.90   n/a    4.73         1.84      6.61  1.06     0.951      0.398
bigint256_arith         1.00      3.83     3.85   2.42   n/a    4.24         2.39      5.36  1.15     0.707      0.438
Geomean                 1.00      9.27     9.34   1.94   n/a    6.20         1.12      9.80  1.66     1.14       0.211
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                           modernc.org/                     QuickJS  v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    otto  quickjs       BeastJS  QJS       (C)      --jitless  v8go
empty_loop              ns      2.37      39.4       38.9      4.39  n/a     13.8          2.27      20.2      4.04     5.60      0.532
empty_down_loop         ns      3.37      38.3       38.4      4.47  n/a     15.3          2.51      22.7      4.52     6.13      0.532
empty_down_loop2        ns      2.46      47.3       45.8      4.25  n/a     18.7          3.63      33.5      5.39     6.33      0.539
empty_do_loop           ns      3.34      44.2       44.2      4.42  n/a     16.1          2.38      20.0      5.32     5.14      0.538
date_now                ns     41.1      118        118       35.0   n/a     90.0         40.2      144       22.1     32.0      24.4
date_parse              µs      1.44       3.34       3.31     2.27  n/a     10.5          1.46       8.22     2.99     4.09      4.06
prop_read               ns     13.1      190        188       18.1   n/a     85.9         11.9      124       27.0     22.1       1.12
prop_write              ns      8.57     197        142        9.41  n/a     57.5          8.63      95.0     16.2     16.4       0.533
prop_update             ns     30.4      275        271       29.1   n/a    100           20.3      234       26.6     39.1       1.56
prop_create             ns    524       2584       2625      579     n/a   1709          360       2693      568      261       133
prop_clone              ns    188       3920       3812      196     n/a   2835          386       2241      767       26.4      20.7
prop_delete             ns    548       5187       5192     1111     n/a   4273          874       3538     1091      497       402
array_read              ns     27.2      391        393       54.9   n/a    168           24.7      285       61.7     73.8       4.69
array_write             ns     19.0      228        224       23.6   n/a    139           21.7      629       32.8     63.0       1.36
array_update            ns    121        716        606       79.2   n/a    206           58.8      656       71.2    144         3.55
array_prop_create       µs      6.96     110        210       23.3   n/a     27.7          8.33      94.8     11.9     13.7       1.90
array_slice             µs      1.30      37.8       37.5      2.65  n/a     57.4          1.25      26.7     10.3      0.118     0.0860
array_length_read       ns     11.7      185        185       18.5   n/a     83.9         11.4      115       26.5     21.6       2.89
array_length_decr       µs      7.22     123        131       65.7   n/a    126           14.2       85.0     21.8     26.1      17.7
array_hole_length_decr  µs     15.5      125        126       57.7   n/a    155           40.7      138       49.4     26.4      17.7
array_push              µs      8.62      87.4       88.8     12.7   n/a     48.7          6.71      64.1     11.4      7.54      0.927
array_pop               µs      7.00      71.6       72.5     27.9   n/a    131           13.5       70.0     19.6      8.49      1.22
typed_array_read        ns     60.7      414        416       80.0   n/a    341           61.8      288       62.7     86.8       4.68
typed_array_write       ns     30.7      393        393       90.0   n/a    216           50.2      633       56.2     67.6       1.36
arguments_read          ns    135       3652       3728      217     n/a   1461          127           n/a   282      208        32.8
arguments_strict_read   ns    132       3510       3570      217     n/a   1127          127           n/a   231      193        22.6
global_read             ns     12.0      167        173       17.6   n/a     56.6          9.15     104       26.6     16.9       0.695
global_write            ns      7.74     240        228       17.0   n/a     68.1          6.63     144       14.6     15.5       0.827
global_write_strict     ns      7.31     283        291       17.2   n/a     70.7          6.72     139       14.5     15.4       0.822
local_destruct          ns     85.2      810        815      116     n/a   1179          130       3881      191      186         7.12
global_destruct         ns    103       1131       1150      108     n/a   1083          119       1351      169      195        12.9
global_destruct_strict  ns    103       1294       1358      110     n/a   1103          119       1319      172      194        12.8
global_func_call        ns     29.6      301        301       66.6   n/a    283           27.4      228       59.0     73.0       0.469
func_call               ns     23.0      245        245       63.5   n/a    278           26.2      185       58.2     67.5       0.443
func_closure_call       ns     21.6      241        243       72.9   n/a    279           30.2      195       61.7     62.2       9.61
int_arith               µs      5.50      78.7       79.6      8.22  n/a     32.5          4.46      46.9     10.2     10.0       0.353
float_arith             µs      8.28     129        138        9.38  n/a     35.1          6.14      59.2     12.2     17.0       0.725
map_set_string          µs    105        406        401       95.4   n/a    518          138        468      134       59.1      21.9
map_set_int             µs     69.4      267        261       71.9   n/a    296           66.5     4530       75.9     54.7      14.1
map_set_bigint          µs     95.9      406        404      146     n/a    474           83.2     8776       83.4    110        70.8
map_delete              µs    184        461        453      112     n/a    547          165           n/a   130       57.2      29.0
weak_map_set            µs     73.5   135753     166569     2103     n/a    215           52.2         n/a    45.4     40.2      18.9
weak_map_delete         µs    119       3187       2812      135     n/a    461           87.8         n/a   110       86.3      34.7
array_for               ns    504       7250       7350      866     n/a   3221          472       4810     1189     2909        97.3
array_for_in            µs      2.40      30.4       31.5      4.12  n/a     20.3          3.02      12.4      3.44     1.49      1.20
array_for_of            ns    770       6091       5908      822     n/a   9824          803       4735     1332     2255       277
math_min                µs     14.8      112        108       24.0   n/a     80.8         16.0       83.5     15.9     16.7       0.273
regexp_ascii            µs    106        952       1161      172     n/a    368          139       1002      109       46.1      29.6
regexp_utf16            µs    104        953       1046      223     n/a    385          166       1083      130       48.1      31.8
regexp_replace          µs    121        889        888      279     n/a    660          250       5079      616       79.5      62.3
string_length           ns     13.0      330        326       17.7   n/a    129            9.71     109       26.4     26.4       2.67
string_build1           µs     12.2       73.6       73.1     28.7   n/a     35.5          9.42     109       12.3     10.7       2.31
string_build1x          µs     14.6       83.0       82.0     32.0   n/a     36.0          9.21     110       13.3     12.0       2.54
string_build2c          µs     12.6       72.4       73.3     28.8   n/a     36.1          9.25     128       14.1     10.2       2.20
string_build2           µs     12.1       73.2       72.2     27.9   n/a     91.9         10.6      117       37.9     10.9       2.34
string_build3           µs     13.5       83.0       82.2     23.5   n/a     93.9         26.9      114       25.8     11.4       2.19
string_build4           µs     32.4       78.8       78.2     33.5   n/a    103           33.3      122       39.5     10.9       2.20
string_build_large1     µs    307       1527       1519      545     n/a   2278          192      26904      707      220       149
string_build_large2     µs    346       1928       1876      455     n/a   2377          702      27622      709      245       147
string_concat           ns    312       1604       1604     1589     n/a   2167          560       3490      610      188       167
string_array_join       ns    271       1417       1438      536     n/a   1949          297       1751      590      234       223
string_template         ns    294        684        668     1286     n/a   1450          303       2758      350      236       192
int_to_string           ns     36.8      216        214       79.2   n/a    267           61.6      281       61.9     36.8      10.4
int_toString            ns     42.9      357        346      101     n/a    491           70.7      377       82.7     47.2      17.2
float_to_string         ns    179        451        457      239     n/a    845          137        916      411      127        84.8
float_toString          ns    173        460        453      255     n/a   1057          142       1010      415      136        89.7
float_toFixed           ns    192       1533       1530      428     n/a    698          192        707      192      236       177
float_toPrecision       ns    202        600        567     1499     n/a    761          232        760      224      174       125
float_toExponential     ns    213        557        586     1574     n/a    776          230        737      224      176       122
string_to_int           ns     15.5      110        113       49.7   n/a    152           47.9      158       56.5     14.1       3.49
string_to_float         ns     50.1      149        151       50.5   n/a    182           90.3      176       69.9     30.2      20.2
bigint32_arith          µs      9.11     180        179      113     n/a     85.9         31.5      122       17.4     19.8       3.83
bigint64_arith          µs     24.0      179        180      117     n/a    113           44.0      158       25.5     22.8       9.54
bigint256_arith         µs     50.7      194        195      123     n/a    215          121        271       58.4     35.8      22.2
```

<!-- END jsbench Micro.time -->

## Missing results

<!-- BEGIN jsbench missing -->

- otto in V8 benchmark suite v7 (RegExp): `regexp.js: Line 1096:7 Invalid regular expression: re2: Invalid (?=) <lookahead> (and 1 more errors)`
- QJS in V8 benchmark suite v7 (Encrypt, Decrypt): `ReferenceError: setupEngine is not defined`
- QJS in V8 benchmark suite v7 (Earley, Boyer): `SyntaxError: Octal escape sequences are not allowed in strict mode`
- otto in QuickJS microbench (all 74): `microbench.js: Line 91:18 Unexpected token ) (and 917 more errors)`
- QJS in QuickJS microbench (arguments_read, arguments_strict_read): `ReferenceError: sum is not defined`
- QJS in QuickJS microbench (map_delete, weak_map_set, weak_map_delete): `ReferenceError: len is not defined`

<!-- END jsbench missing -->

## Environment

<!-- BEGIN jsbench environment -->

|  | V8 benchmark suite v7 | QuickJS microbench |
| --- | --- | --- |
| date | 2026-11-29T03:28:25+09:00 | 2026-11-29T03:31:24+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.3.0-alpha.0.20261128182147-b8db9f773c4b | v0.3.0-alpha.0.20261128182147-b8db9f773c4b |
| github.com/dop251/goja | v0.0.0-20261118204651-8dfece3d1e1d | v0.0.0-20261118204651-8dfece3d1e1d |
| github.com/grafana/sobek | v0.0.0-20261119094010-6eceb967bb5b | v0.0.0-20261119094010-6eceb967bb5b |
| github.com/MoeForge/moejs | v0.1.1 | v0.1.1 |
| github.com/robertkrimen/otto | v0.5.1 | v0.5.1 |
| modernc.org/quickjs | v0.27.0 | v0.27.0 |
| github.com/liustack/beastjs | v0.33.3 | v0.33.3 |
| github.com/fastschema/qjs | v0.0.6 | v0.0.6 |
| github.com/bellard/quickjs | v0.0.0-20260604125329-3d5e064e9dd6 | v0.0.0-20260604125329-3d5e064e9dd6 |
| github.com/tommie/v8go | v0.44.0 | v0.44.0 |
| rounds | 1 | 1 |
| benchtime | 1s | 200ms |
| load-start | 5.35 4.64 5.09 | 3.92 4.25 4.84 |
| load-end | 3.92 4.25 4.84 | 3.32 3.67 4.39 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
