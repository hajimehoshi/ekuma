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
Richards      1.00    5.65   5.60  1.02   38.0   4.86          0.919     4.68  1.61     1.07       0.0302
DeltaBlue     1.00    5.41   5.33  1.11   46.0   5.35          1.14      4.89  1.52     1.12       0.0142
Encrypt       1.00   10.1    9.96  1.19   43.1   5.55          0.890      n/a  1.50     1.31       0.0299
Decrypt       1.00   10.2   10.1   1.20   44.7   5.70          0.917      n/a  1.52     1.33       0.0288
RayTrace      1.00    9.90   9.82  1.07   44.0   5.88          1.01      8.41  1.77     0.838      0.0276
Earley        1.00    6.63   7.08  1.00   36.6   5.52          1.19       n/a  1.59     0.633      0.0395
Boyer         1.00    6.75   6.79  0.849  40.3   5.39          0.661      n/a  1.24     0.686      0.0455
RegExp        1.00    8.36   8.46  0.847    n/a  9.28          0.989    21.8   5.47     0.450      0.167
Splay         1.00    5.79   5.50  0.919  28.8   3.70          0.739     4.29  1.17     0.656      0.119
NavierStokes  1.00   12.8   13.3   0.908  56.0   4.21          0.831     8.11  1.49     1.69       0.0996
Geomean       1.00    7.82   7.84  1.00   41.4   5.39          0.916     7.25  1.69     0.908      0.0453
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                modernc.org/                    QuickJS  v8go
Benchmark     Unit  Ekuma   goja     Sobek    moejs   otto      quickjs       BeastJS  QJS      (C)      --jitless  v8go
Richards      ms      1.62     9.14     9.06    1.65     61.5      7.86         1.49      7.58     2.60    1.73       0.0489
DeltaBlue     ms      2.71    14.7     14.4     3.02    125       14.5          3.09     13.2      4.13    3.02       0.0384
Encrypt       ms      2.46    24.7     24.5     2.92    106       13.6          2.19       n/a     3.69    3.23       0.0734
Decrypt       ms     45.1    462      456      54.1    2015      257           41.3        n/a    68.7    60.0        1.30
RayTrace      ms     13.1    130      129      14.1     577       77.2         13.3     110       23.2    11.0        0.362
Earley        ms      2.46    16.3     17.4     2.46     90.0     13.6          2.92       n/a     3.91    1.55       0.0969
Boyer         ms     45.3    305      307      38.5    1826      244           29.9        n/a    56.0    31.1        2.06
RegExp        ms     25.9    217      219      21.9        n/a   240           25.6     564      142      11.7        4.33
Splay         µs    946     5476     5197     869     27198     3495          699      4055     1103     620        113
NavierStokes  ms     29.4    375      391      26.6    1645      123           24.4     238       43.6    49.6        2.92
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                               modernc.org/                  QuickJS  v8go
Benchmark               Ekuma  goja     Sobek    moejs   otto  quickjs       BeastJS  QJS    (C)      --jitless  v8go
empty_loop              1.00     16.6     16.7    1.91   n/a    6.17         1.03      8.66  1.69     2.39       0.227
empty_down_loop         1.00     12.2     12.2    1.36   n/a    4.18         0.705     6.07  1.25     1.56       0.165
empty_down_loop2        1.00     18.4     18.5    1.73   n/a    7.54         1.43     13.2   2.15     2.55       0.222
empty_do_loop           1.00     13.4     13.4    1.34   n/a    4.87         0.684     6.08  1.64     1.56       0.165
date_now                1.00      2.25     2.21   0.687  n/a    1.71         0.765     2.74  0.426    0.566      0.470
date_parse              1.00      2.43     2.42   2.50   n/a    7.64         1.05      6.02  2.18     2.91       2.69
prop_read               1.00     14.3     14.7    1.37   n/a    6.74         0.901     9.14  2.09     1.62       0.0841
prop_write              1.00     15.9     15.7    1.05   n/a    6.56         0.997    10.6   1.82     1.82       0.105
prop_update             1.00      9.17     9.13   0.972  n/a    3.38         0.624     7.26  0.902    1.34       0.0528
prop_create             1.00      6.10     6.20   1.40   n/a    4.10         0.883     6.68  1.41     0.564      0.227
prop_clone              1.00     20.9     21.1    1.31   n/a   15.7          2.14     12.6   4.40     0.149      0.119
prop_delete             1.00      9.23     9.13   1.89   n/a    7.41         1.50      6.33  1.96     0.947      0.750
array_read              1.00     15.8     15.6    2.19   n/a    6.41         0.939    11.0   2.31     2.74       0.180
array_write             1.00     13.2     12.8    1.37   n/a    7.64         1.24     34.6   1.78     3.47       0.0756
array_update            1.00      8.07     8.00   1.17   n/a    3.02         0.850     8.67  0.919    1.89       0.0461
array_prop_create       1.00     13.8     12.5    2.63   n/a    3.01         0.940    10.4   1.37     1.56       0.220
array_slice             1.00     28.8     29.2    1.99   n/a   44.4          0.940    20.5   8.04     0.0935     0.0683
array_length_read       1.00     16.1     16.3    1.62   n/a    7.34         1.04     10.4   2.42     1.99       0.263
array_length_decr       1.00     14.9     14.6    7.47   n/a   14.5          1.61     10.7   2.67     3.33       2.22
array_hole_length_decr  1.00      8.09     8.47   3.87   n/a   10.2          2.66      9.23  3.03     1.75       1.14
array_push              1.00     10.6     10.1    1.45   n/a    5.35         0.778     7.26  1.93     0.882      0.108
array_pop               1.00     10.7     10.3    3.87   n/a   17.8          1.84      9.32  2.77     1.12       0.174
typed_array_read        1.00      7.91     7.87   1.55   n/a    6.44         1.21      5.54  1.23     1.68       0.100
typed_array_write       1.00     11.4     11.6    2.65   n/a    6.32         1.47     18.6   1.61     1.94       0.0402
arguments_read          1.00     27.0     28.3    1.59   n/a   11.1          0.963      n/a  2.10     1.58       0.242
arguments_strict_read   1.00     26.5     26.5    1.64   n/a    8.34         0.954      n/a  1.76     1.45       0.244
global_read             1.00     14.9     14.2    1.48   n/a    4.74         0.751     8.54  2.19     1.39       0.0573
global_write            1.00     34.2     30.2    2.07   n/a    9.23         0.866    18.7   1.93     2.03       0.109
global_write_strict     1.00     37.9     37.4    2.06   n/a    9.15         0.868    18.7   1.91     2.06       0.108
local_destruct          1.00      9.46     9.44   1.38   n/a   13.9          1.56     45.5   2.13     2.09       0.0824
global_destruct         1.00     11.5     11.3    1.04   n/a   10.7          1.14     12.9   1.67     1.88       0.126
global_destruct_strict  1.00     12.7     13.0    1.06   n/a   10.7          1.16     12.6   1.64     1.92       0.125
global_func_call        1.00      9.34     9.59   2.08   n/a    8.97         0.855     7.12  1.82     2.03       0.0141
func_call               1.00     10.2      9.97   2.56   n/a   11.1          1.08      7.38  2.38     2.74       0.0181
func_closure_call       1.00     10.7     10.9    3.14   n/a   12.4          1.39      8.43  2.67     2.71       0.429
int_arith               1.00     15.2     15.1    1.53   n/a    5.75         0.783     8.48  1.83     1.85       0.0657
float_arith             1.00     16.6     16.7    1.16   n/a    4.29         0.754     7.42  1.59     2.18       0.0909
map_set_string          1.00      3.89     4.20   0.941  n/a    5.00         1.36      5.56  1.31     0.564      0.217
map_set_int             1.00      3.82     3.73   1.00   n/a    4.22         0.947    64.3   1.09     0.786      0.193
map_set_bigint          1.00      4.61     4.68   1.64   n/a    5.14         0.900    95.3   0.923    1.28       0.793
map_delete              1.00      3.56     3.49   0.823  n/a    4.01         1.25       n/a  1.02     0.470      0.211
weak_map_set            1.00   2002     1516     29.1    n/a    2.87         0.681      n/a  0.607    0.529      0.249
weak_map_delete         1.00     26.1     27.4    1.17   n/a    3.94         0.744      n/a  0.923    0.699      0.300
array_for               1.00     13.4     13.4    1.58   n/a    5.93         0.905     9.96  2.36     3.93       0.190
array_for_in            1.00      9.26     9.45   1.18   n/a    5.66         0.858     3.84  1.10     0.471      0.379
array_for_of            1.00      7.40     7.37   1.02   n/a   12.2          1.02      5.69  1.67     2.84       0.351
math_min                1.00      6.97     6.94   1.53   n/a    5.18         1.02      5.41  1.03     1.18       0.0194
regexp_ascii            1.00      9.55     9.45   1.83   n/a    3.66         1.39     10.4   1.11     0.466      0.306
regexp_utf16            1.00      9.14     9.15   2.09   n/a    3.60         1.57     10.3   1.23     0.467      0.299
regexp_replace          1.00      7.50     7.48   2.33   n/a    5.60         2.08     43.4   5.05     0.660      0.502
string_length           1.00     23.4     23.3    1.25   n/a    9.02         0.697     7.56  1.91     1.87       0.142
string_build1           1.00      5.75     5.82   2.25   n/a    2.77         0.728     8.48  0.940    0.849      0.175
string_build1x          1.00      6.22     6.04   2.36   n/a    2.94         0.794     8.69  0.981    0.857      0.182
string_build2c          1.00      5.80     5.89   2.37   n/a    2.94         0.736     9.75  1.09     0.796      0.172
string_build2           1.00      6.24     6.24   2.27   n/a    7.24         0.891     9.55  3.04     0.877      0.189
string_build3           1.00      6.27     6.31   1.76   n/a    7.05         2.03      8.47  1.93     0.863      0.165
string_build4           1.00      2.45     2.42   0.935  n/a    3.15         1.07      3.92  1.22     0.338      0.0691
string_build_large1     1.00      5.14     5.34   1.84   n/a    7.36         0.634    89.2   2.31     0.705      0.468
string_build_large2     1.00      5.32     5.16   1.28   n/a    6.44         1.97     75.0   1.94     0.681      0.408
string_concat           1.00      5.16     5.01   5.07   n/a    6.68         1.73     11.1   1.92     0.572      0.524
string_array_join       1.00      5.62     5.70   2.04   n/a    7.50         1.14      6.72  2.29     0.906      0.843
string_template         1.00      2.33     2.32   4.40   n/a    5.03         1.06      9.51  1.23     0.885      0.432
int_to_string           1.00      5.93     5.93   2.16   n/a    7.29         1.71      7.72  1.69     1.03       0.284
int_toString            1.00      9.10     7.55   2.15   n/a   10.4          1.48      7.61  1.68     0.962      0.330
float_to_string         1.00      2.83     2.89   1.57   n/a    5.41         0.848     5.61  2.55     0.778      0.527
float_toString          1.00      2.26     2.27   1.25   n/a    5.36         0.710     4.96  2.04     0.649      0.451
float_toFixed           1.00      7.67     7.63   2.13   n/a    3.66         0.982     3.51  0.960    1.18       0.883
float_toPrecision       1.00      2.73     2.72   7.13   n/a    3.63         1.09      3.50  1.05     0.803      0.581
float_toExponential     1.00      2.76     2.58   7.10   n/a    3.58         1.08      3.47  1.13     1.17       0.597
string_to_int           1.00      7.65     7.54   3.41   n/a    9.93         3.25     10.4   3.71     0.950      0.235
string_to_float         1.00      3.14     3.07   1.01   n/a    3.76         1.85      3.58  1.39     0.613      0.418
bigint32_arith          1.00     20.9     21.2   13.1    n/a   10.3          3.94     11.6   2.07     2.35       0.322
bigint64_arith          1.00      7.58     7.59   4.63   n/a    4.78         1.86      7.17  1.08     0.937      0.869
bigint256_arith         1.00      3.85     3.83   2.43   n/a    4.12         1.93      5.75  1.15     0.715      0.438
Geomean                 1.00      9.33     9.24   1.95   n/a    6.18         1.12      9.73  1.67     1.14       0.212
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                           modernc.org/                     QuickJS  v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    otto  quickjs       BeastJS  QJS       (C)      --jitless  v8go
empty_loop              ns      2.39      39.7       40.0      4.57  n/a      14.7         2.45      20.7      4.05     5.71      0.542
empty_down_loop         ns      3.31      40.3       40.5      4.51  n/a      13.8         2.33      20.1      4.13     5.15      0.546
empty_down_loop2        ns      2.52      46.4       46.5      4.36  n/a      19.0         3.61      33.4      5.43     6.43      0.558
empty_do_loop           ns      3.31      44.3       44.3      4.45  n/a      16.1         2.27      20.1      5.44     5.15      0.547
date_now                ns     53.9      121        119       37.1   n/a      92.4        41.3      148       23.0     30.6      25.3
date_parse              µs      1.43       3.46       3.46     3.58  n/a      10.9         1.51       8.60     3.11     4.15      3.85
prop_read               ns     13.1      187        193       17.9   n/a      88.0        11.8      120       27.3     21.1       1.10
prop_write              ns      9.04     143        142        9.46  n/a      59.3         9.02      95.7     16.5     16.5       0.946
prop_update             ns     30.1      276        274       29.2   n/a     102          18.8      218       27.1     40.2       1.59
prop_create             ns    412       2512       2556      579     n/a    1691         364       2753      581      232        93.5
prop_clone              ns    180       3748       3788      235     n/a    2828         385       2268      790       26.7      21.3
prop_delete             ns    581       5363       5304     1098     n/a    4307         872       3677     1138      550       436
array_read              ns     26.4      417        410       57.7   n/a     169          24.8      290       61.0     72.2       4.75
array_write             ns     17.8      236        228       24.4   n/a     136          22.2      616       31.8     61.8       1.35
array_update            ns     70.2      566        562       82.2   n/a     212          59.7      609       64.6    133         3.24
array_prop_create       µs      8.80     121        110       23.2   n/a      26.5         8.27      91.2     12.1     13.7       1.94
array_slice             µs      1.30      37.6       38.1      2.59  n/a      57.9         1.23      26.7     10.5      0.122     0.0891
array_length_read       ns     11.1      178        181       17.9   n/a      81.2        11.5      115       26.7     22.0       2.90
array_length_decr       µs      7.98     119        117       59.6   n/a     116          12.8       85.0     21.3     26.5      17.7
array_hole_length_decr  µs     15.2      123        129       58.8   n/a     155          40.4      140       46.1     26.6      17.3
array_push              µs      8.77      93.0       88.9     12.7   n/a      46.9         6.82      63.7     16.9      7.73      0.946
array_pop               µs      7.33      78.3       75.7     28.4   n/a     130          13.5       68.3     20.3      8.24      1.28
typed_array_read        ns     51.5      408        406       80.0   n/a     332          62.1      285       63.3     86.5       5.18
typed_array_write       ns     34.6      393        401       91.8   n/a     218          50.9      644       55.5     67.2       1.39
arguments_read          ns    136       3659       3845      216     n/a    1510         131           n/a   285      214        32.9
arguments_strict_read   ns    135       3576       3573      221     n/a    1124         129           n/a   237      195        32.9
global_read             ns     12.0      179        171       17.9   n/a      57.0         9.03     103       26.3     16.7       0.690
global_write            ns      7.56     258        228       15.7   n/a      69.7         6.55     142       14.6     15.4       0.821
global_write_strict     ns      7.69     291        288       15.8   n/a      70.3         6.67     144       14.7     15.8       0.827
local_destruct          ns     87.4      827        825      120     n/a    1213         136       3975      186      183         7.20
global_destruct         ns    103       1184       1156      107     n/a    1096         117       1326      171      193        12.9
global_destruct_strict  ns    102       1298       1337      109     n/a    1093         118       1295      168      196        12.8
global_func_call        ns     32.6      304        312       67.7   n/a     292          27.9      232       59.2     66.1       0.460
func_call               ns     24.7      252        246       63.4   n/a     275          26.6      182       58.9     67.8       0.448
func_closure_call       ns     22.9      246        249       72.0   n/a     285          31.9      193       61.3     62.1       9.83
int_arith               µs      5.20      79.1       78.7      7.93  n/a      29.9         4.07      44.0      9.49     9.64      0.342
float_arith             µs      8.01     133        134        9.29  n/a      34.4         6.04      59.4     12.8     17.4       0.728
map_set_string          µs    104        405        437       98.1   n/a     521         142        580      137       58.7      22.6
map_set_int             µs     72.0      275        268       72.0   n/a     304          68.1     4628       78.4     56.5      13.9
map_set_bigint          µs     93.0      428        435      152     n/a     477          83.7     8861       85.8    119        73.8
map_delete              µs    126        450        441      104     n/a     507         158           n/a   128       59.4      26.6
weak_map_set            µs     75.5   151168     114494     2196     n/a     217          51.4         n/a    45.9     40.0      18.8
weak_map_delete         µs    119       3111       3265      139     n/a     469          88.5         n/a   110       83.2      35.7
array_for               ns    528       7058       7078      835     n/a    3130         477       5252     1247     2072       100
array_for_in            µs      3.19      29.5       30.1      3.75  n/a      18.0         2.74      12.2      3.50     1.50      1.21
array_for_of            ns    827       6120       6095      846     n/a   10113         846       4703     1379     2352       290
math_min                µs     15.8      110        109       24.2   n/a      81.7        16.1       85.4     16.2     18.7       0.307
regexp_ascii            µs     99.6      951        941      182     n/a     364         139       1039      111       46.4      30.5
regexp_utf16            µs    105        961        962      220     n/a     378         165       1080      129       49.1      31.4
regexp_replace          µs    122        913        911      283     n/a     683         253       5292      615       80.4      61.2
string_length           ns     14.4      338        337       18.0   n/a     130          10.1      109       27.5     27.1       2.05
string_build1           µs     12.9       73.9       74.9     28.9   n/a      35.7         9.36     109       12.1     10.9       2.25
string_build1x          µs     12.4       77.3       75.1     29.3   n/a      36.5         9.87     108       12.2     10.6       2.25
string_build2c          µs     12.8       74.3       75.4     30.4   n/a      37.7         9.42     125       13.9     10.2       2.21
string_build2           µs     12.7       79.2       79.1     28.8   n/a      91.9        11.3      121       38.6     11.1       2.40
string_build3           µs     13.8       86.7       87.1     24.4   n/a      97.4        28.1      117       26.7     11.9       2.27
string_build4           µs     33.1       81.3       80.1     31.0   n/a     104          35.3      130       40.3     11.2       2.29
string_build_large1     µs    306       1573       1634      562     n/a    2252         194      27280      707      216       143
string_build_large2     µs    366       1946       1888      467     n/a    2353         719      27415      709      249       149
string_concat           ns    330       1705       1656     1673     n/a    2207         572       3659      633      189       173
string_array_join       ns    266       1496       1519      543     n/a    1997         304       1791      610      241       225
string_template         ns    294        687        682     1294     n/a    1481         311       2800      362      260       127
int_to_string           ns     36.7      218        218       79.3   n/a     267          62.6      283       61.8     37.9      10.4
int_toString            ns     49.6      452        375      107     n/a     518          73.4      378       83.4     47.8      16.4
float_to_string         ns    162        458        469      255     n/a     878         138        910      414      126        85.6
float_toString          ns    206        466        467      257     n/a    1104         146       1022      419      134        92.9
float_toFixed           ns    201       1544       1535      430     n/a     736         198        706      193      238       178
float_toPrecision       ns    214        584        583     1525     n/a     776         234        749      225      172       124
float_toExponential     ns    217        600        560     1542     n/a     777         235        755      246      255       130
string_to_int           ns     15.2      117        115       52.0   n/a     152          49.6      159       56.6     14.5       3.58
string_to_float         ns     50.3      158        154       50.9   n/a     189          93.0      180       69.8     30.8      21.0
bigint32_arith          µs      8.68     181        184      114     n/a      89.5        34.2      100       18.0     20.4       2.79
bigint64_arith          µs     24.2      183        183      112     n/a     115          45.0      173       26.1     22.6      21.0
bigint256_arith         µs     51.2      197        196      124     n/a     211          99.0      294       59.1     36.6      22.4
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
| date | 2026-11-28T22:18:29+09:00 | 2026-11-28T22:21:29+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.3.0-alpha.0.20261128124102-6d286989d8bf | v0.3.0-alpha.0.20261128124102-6d286989d8bf |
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
| load-start | 10.91 7.24 6.68 | 9.62 8.77 7.46 |
| load-end | 9.62 8.77 7.46 | 8.86 9.47 8.17 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
