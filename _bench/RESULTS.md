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
                                                           go-quickjs     go-quickjs  modernc.org/  modernc.org/                  QuickJS                   v8go           v8go
Benchmark     Ekuma  goja   Sobek  moejs  Paserati  otto   (interpreter)  (JIT)       quickjs       jit/js (JIT)  BeastJS  QJS    (C)      go-spidermonkey  (interpreter)  (JIT)
Richards      1.00    5.84   7.01  1.27    7.04     40.9   1.04           0.193        3.87         1.76          1.13      5.90  1.77     6.33             1.32           0.0496
DeltaBlue     1.00    6.35   7.98  1.69    7.87     59.1   1.23           0.158        5.24         2.19          1.75      7.37  2.31     7.84             1.65           0.0202
Encrypt       1.00   11.6   14.1   1.70    6.74     57.3   1.03           0.229        3.91         0.862         1.29       n/a  2.16     6.02             1.86           0.0432
Decrypt       1.00   11.7   14.7   1.80    6.91     59.2   1.06           0.225        3.87         0.812         1.32       n/a  2.20     6.08             1.92           0.0426
RayTrace      1.00   11.9   13.7   1.58   10.3      44.5   1.06           0.298        5.56         2.72          1.57     11.4   2.39     7.05             1.29           0.0417
Earley        1.00    6.05   7.20  1.14    5.33     39.4   0.989          0.598        3.64         2.33          1.47       n/a  1.97     3.60             0.790          0.0484
Boyer         1.00    7.54   9.67  1.24    7.43     54.4   0.908          0.442        4.06         2.01          1.09       n/a  2.07     5.28             1.13           0.0720
RegExp        1.00   14.5   15.0   1.47    8.47       n/a  0.971          0.350       12.4          2.97          1.78     40.3   9.97     8.79             0.832          0.308
Splay         1.00    4.11   6.25  1.06    4.49     31.3   0.975          0.616        2.95         1.81          1.01      5.66  1.58     4.40             0.826          0.230
NavierStokes  1.00   12.9   16.2   1.40    6.51     69.3   0.890          0.218        4.16         0.982         1.10     10.7   1.97     7.66             2.15           0.146
Geomean       1.00    8.56  10.5   1.41    6.94     49.2   1.01           0.300        4.56         1.68          1.33     10.3   2.38     6.11             1.29           0.0699
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                          go-quickjs     go-quickjs  modernc.org/  modernc.org/                    QuickJS                   v8go           v8go
Benchmark     Unit  Ekuma   goja     Sobek    moejs   Paserati  otto      (interpreter)  (JIT)       quickjs       jit/js (JIT)  BeastJS  QJS      (C)      go-spidermonkey  (interpreter)  (JIT)
Richards      ms      1.29     7.52     9.05    1.64     9.09      52.7     1.35           0.249        4.99          2.28         1.46      7.60     2.28     8.16            1.71           0.0638
DeltaBlue     ms      1.77    11.3     14.4     3.03    13.8      106       2.19           0.282        9.29          4.57         3.10     13.1      4.15    15.2             2.98           0.0359
Encrypt       ms      1.71    19.5     24.1     2.91    11.5       97.3     1.75           0.390        6.68          1.45         2.18       n/a     3.69    10.3             3.16           0.0731
Decrypt       ms     31.2    366      457      54.5    215       1844      33.1            6.98       120            24.6         41.1        n/a    68.4    189              59.9            1.32
RayTrace      ms      8.53   100      117      13.6     92.0      392       9.21           2.59        47.9          24.8         13.2      97.6     20.4     60.2            11.0            0.356
Earley        ms      1.96    11.9     14.1     2.23    10.4       78.0     1.92           1.17         7.17          4.64         2.94       n/a     4.00     7.05            1.54           0.0948
Boyer         ms     27.4    207      265      33.9    209       1499      24.9           12.3        112            54.6         30.1        n/a    56.7    145              30.7            2.00
RegExp        ms     14.1    203      209      20.5    118           n/a   13.7            4.93       175            41.5         24.8     564      140      123              11.7            4.33
Splay         µs    685     2835     4307     726     3105      21452     678            422         2019          1237          692      3875     1081     3027             569            158
NavierStokes  ms     21.8    281      354      27.0    142       1509      19.4            4.74        90.6          21.4         24.6     237       43.3    167              46.7            2.91
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                         go-quickjs     go-quickjs  modernc.org/  modernc.org/                   QuickJS                   v8go           v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  (interpreter)  (JIT)       quickjs       jit/js (JIT)  BeastJS  QJS     (C)      go-spidermonkey  (interpreter)  (JIT)
empty_loop              1.00     18.1     18.3    2.06    10.0     n/a   0.556          0.621        6.39          1.03         1.07       9.46   1.88     11.8            2.65           0.249
empty_down_loop         1.00     17.5     17.8    2.04    11.4     n/a   0.475          0.626        6.10          1.00         1.03       9.04   1.92     11.5            2.20           0.252
empty_down_loop2        1.00     21.2     21.4    1.99    11.6     n/a   1.99           0.246        7.28          0.770        1.66      15.0    2.46     11.5            2.81           0.247
empty_do_loop           1.00     13.6     13.5    1.37     8.52    n/a   0.324          0.431        4.17          0.678        0.729      6.22   1.68      5.12           1.53           0.167
date_now                1.00      2.85     2.85   0.870    1.94    n/a   0.937          0.858        2.04          1.56         0.973      3.49   0.535     3.78           0.739          0.582
date_parse              1.00      2.23     2.35   1.52      n/a    n/a   1.08           1.07         5.37          5.49         1.09       6.04   2.03      2.40           2.78           2.62
prop_read               1.00     16.2     16.2    1.59    11.5     n/a   0.837          0.264        5.41          1.10         1.02      10.8    2.33     10.2            1.77           0.100
prop_write              1.00     15.5     20.6    1.33    14.5     n/a   0.875          0.269        6.74          1.27         1.28      13.4    2.32     15.0            2.29           0.0763
prop_update             1.00     32.3     39.3    4.11    26.0     n/a   0.988          0.224       12.2           2.57         2.66      30.1    3.86     25.7            5.48           0.224
prop_create             1.00     10.7      9.71   2.21    13.1     n/a   1.88           1.31         4.99          3.14         1.55      11.5    2.42      3.52           0.946          0.370
prop_clone              1.00     34.1     34.0    1.76    14.2     n/a   0.961          1.02        14.1          13.9          3.90      22.7    7.83     51.1            0.268          0.205
prop_delete             1.00      8.50     8.49   1.83    11.7     n/a   1.08           1.03         3.86          4.10         1.50       6.18   1.91     12.4            0.843          0.678
array_read              1.00     14.7     15.2    2.19     8.95    n/a   0.872          0.274        5.32          0.927        0.954     10.9    2.34     12.1            2.77           0.173
array_write             1.00     13.5     13.7    1.46    13.2     n/a   0.828          0.427        6.64          0.912        1.29      37.2    1.92     15.4            3.76           0.0809
array_update            1.00     30.5     32.0    5.17    21.6     n/a   1.01           0.790       10.9           2.45         3.82      38.4    4.07     38.2            8.32           0.206
array_prop_create       1.00     14.6     16.5    3.36     7.20    n/a   1.19           0.699        4.07          1.57         1.30      14.2    1.82      8.05           2.10           0.285
array_slice             1.00     66.9     67.7    4.36    20.6     n/a   3.58           3.72        41.7          42.4          2.45      52.3   20.3       1.23           0.245          0.182
array_length_read       1.00     19.3     21.8    2.15    13.3     n/a   1.14           0.369        8.39          1.50         1.42      14.0    3.22     13.9            2.49           0.325
array_length_decr       1.00     16.2     17.2    9.53     9.99    n/a   1.10           0.766        9.94          8.56         2.39      14.0    3.47     10.9            4.12           2.81
array_hole_length_decr  1.00      9.84    10.3    5.01     8.85    n/a   0.570          0.390        7.48          6.28         3.78      11.9    3.86      5.58           2.17           1.48
array_push              1.00     13.6     14.6    2.00    11.1     n/a   0.970          0.271        6.09          5.41         1.12      10.8    1.86      9.44           1.25           0.155
array_pop               1.00     12.8     13.7    5.53    15.5     n/a   1.00           0.440       13.6          11.4          2.94      13.1    3.90     12.4            1.63           0.238
typed_array_read        1.00      9.56     9.99   1.93     7.05    n/a   0.956          0.174        3.83          1.75         1.53       6.96   1.55      8.80           1.89           0.115
typed_array_write       1.00      9.24    14.2    3.34    16.8     n/a   0.960          0.335        5.26          2.15         1.81      23.1    2.05     13.7            2.49           0.0499
arguments_read          1.00     21.7     22.0    1.40    11.3     n/a   1.10           0.129        5.66          1.06         0.843       n/a   1.87      7.05           1.29           0.169
arguments_strict_read   1.00     21.7     22.2    1.41    11.5     n/a   1.14           0.132        3.81          0.998        0.859       n/a   1.55      7.07           1.31           0.207
global_read             1.00     15.2     15.5    1.66     7.74    n/a   0.907          0.277        4.18          0.745        0.841      9.83   2.43     10.8            1.49           0.0641
global_write            1.00     34.1     34.3    2.38    20.1     n/a   1.03           0.829        7.51          4.12         1.04      21.2    2.22     19.6            2.34           0.123
global_write_strict     1.00     42.7     47.1    2.41    19.1     n/a   1.04           0.847        7.51          4.13         1.04      21.3    2.24     19.8            2.35           0.124
local_destruct          1.00      6.86     9.74   1.44    24.4     n/a   1.17           0.816        7.41          3.63         1.67      49.3    2.41     48.2            2.42           0.0933
global_destruct         1.00      8.18    10.8    1.04    19.6     n/a   0.848          0.762        5.08          3.08         1.19      13.0    1.69     39.2            1.89           0.132
global_destruct_strict  1.00     10.0     12.2    1.04    19.5     n/a   0.851          0.764        5.20          3.27         1.21      13.0    1.71     39.7            1.93           0.138
global_func_call        1.00     17.9     17.8    4.05    14.4     n/a   1.06           0.179       10.7           3.91         1.62      13.7    3.50     16.2            4.02           0.0305
func_call               1.00     16.4     16.2    4.20    15.7     n/a   1.00           0.205       11.8           4.12         1.80      12.3    3.95     14.6            4.48           0.0324
func_closure_call       1.00     17.6     17.7    5.16    20.8     n/a   1.22           1.41        12.6           4.54         2.28      14.0    4.47     17.8            4.48           0.698
int_arith               1.00     20.7     23.2    2.31    10.9     n/a   1.14           0.421        7.96          0.976        1.23      12.4    2.76     12.5            2.76           0.100
float_arith             1.00     27.9     32.0    2.30    11.4     n/a   1.01           0.355        7.59          1.13         1.55      14.5    2.99     14.0            4.04           0.177
map_set_string          1.00      4.35     4.48   1.07     5.58    n/a   1.10           0.717        4.38          3.20         1.57       5.26   1.49      5.07           0.630          0.233
map_set_int             1.00      3.97     4.27   1.15     6.54    n/a   1.02           0.781        3.71          2.38         1.12      76.7    1.31      5.17           0.925          0.268
map_set_bigint          1.00      4.63     4.68   1.62      n/a    n/a   1.00           0.634        3.76          2.49         1.02     105      1.00      5.48           1.31           0.871
map_delete              1.00      3.90     4.03   0.937    6.06    n/a   1.05           0.723        3.56          2.73         1.49        n/a   1.21      4.46           0.540          0.226
weak_map_set            1.00   3220     3699     37.1      3.04    n/a   1.02           1.39         2.31          1.55         0.914       n/a   0.767     3.49           0.659          0.298
weak_map_delete         1.00    330      103      1.08     4.81    n/a   1.42           1.26         3.01          1.84         0.838       n/a   0.989     4.18           0.744          0.317
array_for               1.00     12.4     14.5    1.72     8.84    n/a   0.876          0.274        5.81          0.984        0.947      9.53   2.25     10.9            2.62           0.198
array_for_in            1.00     31.8     34.4    5.10    14.7     n/a   1.24           1.16        12.6          12.0          4.19      19.4    5.46      9.96           2.15           1.82
array_for_of            1.00     12.9     16.9    2.36    15.2     n/a   1.06           0.753       11.8           2.51         2.36      13.6    3.92    150              6.70           0.714
math_min                1.00      6.56     7.38   1.60     5.29    n/a   0.925          0.0997       4.56          3.11         1.11       5.85   1.07      8.13           1.17           0.0186
regexp_ascii            1.00      8.17     8.34   1.61     4.12    n/a   0.989          0.626        2.59          2.10         1.43      10.5    1.14      4.07           0.437          0.277
regexp_utf16            1.00      7.85     8.09   1.84     3.75    n/a   1.09           0.743        2.45          2.01         1.57      10.2    1.23      3.77           0.408          0.253
regexp_replace          1.00      6.40     6.63   2.13     3.71    n/a   1.20           0.781        3.57          3.77         1.99      42.3    4.84     14.9            0.677          0.496
string_length           1.00     21.6     32.6    1.81    11.0     n/a   0.884          0.292        8.14          5.88         1.02      11.2    2.69     11.5            2.54           0.275
string_build1           1.00     10.5     11.7    4.29    18.0     n/a   0.991          0.853        5.19          3.74         1.57      18.3    1.93      8.42           1.82           0.377
string_build1x          1.00     10.4     11.7    4.30    17.6     n/a   0.982          0.852        5.22          3.73         1.57      18.3    1.93      8.01           1.81           0.372
string_build2c          1.00      9.93    11.2    4.13    24.2     n/a   0.931          0.976        5.16          3.77         1.51      19.9    2.13      8.07           1.66           0.357
string_build2           1.00     10.2     11.5    4.15    17.3     n/a   0.960          0.833       10.2           9.94         1.92      19.2    6.09      8.23           1.82           0.369
string_build3           1.00     10.3     11.4    3.01    15.6     n/a   1.60           1.27         8.35          8.21         3.74      16.9    3.82      7.01           1.72           0.326
string_build4           1.00      2.65     2.96   1.08     4.46    n/a   0.954          0.197        2.54          2.27         1.34       4.70   1.48      2.21           0.430          0.0877
string_build_large1     1.00      8.98     9.96   3.45   669       n/a   0.910          1.04         9.80          8.80         1.31     185      4.84      7.10           1.55           1.05
string_build_large2     1.00      9.50    10.5    2.55   594       n/a   1.39           1.00         8.87          8.72         4.40     170      4.33      6.16           1.57           0.901
string_concat           1.00      7.46     7.63   7.52     8.63    n/a   1.30           1.24         5.10          5.02         2.75      18.3    3.04     19.1            0.961          0.857
string_array_join       1.00      7.00     7.07   2.72     3.69    n/a   0.888          0.729        4.23          4.15         1.63       9.04   3.06      2.59           1.19           1.13
string_template         1.00      5.37     5.22   8.72    11.5     n/a   3.13           1.89         6.13          6.00         2.43      22.2    2.83      7.88           2.21           1.60
int_to_string           1.00      5.84     5.94   2.14     6.03    n/a   1.50           0.951        4.69          4.43         1.90       7.75   1.73      3.28           1.00           0.278
int_toString            1.00      7.18     7.22   1.91     5.51    n/a   1.41           0.713        5.70          5.87         1.51       7.57   1.70      6.95           0.902          0.290
float_to_string         1.00      4.26     4.24   2.25     2.34    n/a   0.952          0.973        6.30          6.10         1.41       8.45   3.88      3.83           1.19           0.802
float_toString          1.00      3.93     3.92   2.13     2.70    n/a   0.984          0.868        6.68          6.77         1.25       8.67   3.61      5.53           1.14           0.775
float_toFixed           1.00      8.22     8.17   2.14     2.40    n/a   1.02           0.859        2.67          2.70         1.05       3.78   1.03      3.52           1.29           0.977
float_toPrecision       1.00      3.16     3.17   7.77     2.96    n/a   1.05           0.865        2.95          2.98         1.27       4.10   1.23      3.90           0.940          0.688
float_toExponential     1.00      3.03     3.01   7.82     3.03    n/a   1.15           0.938        2.97          3.02         1.28       4.06   1.23      3.79           0.945          0.668
string_to_int           1.00      8.90    11.4    5.11     5.80    n/a   1.41           0.143       11.8          10.5          4.85      16.3    5.81      5.94           1.43           0.360
string_to_float         1.00      9.83    10.3    4.36     6.33    n/a   1.52           0.306       13.3          12.3          7.93      15.3    6.06      6.67           2.48           1.61
bigint32_arith          1.00     23.1     24.2   15.2     23.1     n/a   1.03           0.208        9.84          8.32         4.86      14.5    2.60     15.0            2.85           3.04
bigint64_arith          1.00     20.8     21.7   13.2     21.2     n/a   0.962          0.211       11.2          10.1          5.85      22.5    3.38     13.4            2.97           1.25
bigint256_arith         1.00      3.18     3.26   2.07     3.21    n/a   1.25           0.993        2.85          2.69         1.88       5.42   1.10      3.28           0.689          0.412
Geomean                 1.00     12.3     13.0    2.66    10.5     n/a   1.06           0.565        6.02          3.21         1.64      14.3    2.37      8.88           1.59           0.306
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                     go-quickjs     go-quickjs  modernc.org/  modernc.org/                     QuickJS                    v8go           v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati  otto  (interpreter)  (JIT)       quickjs       jit/js (JIT)  BeastJS  QJS       (C)       go-spidermonkey  (interpreter)  (JIT)
empty_loop              ns      2.13      38.7       39.0      4.37     21.4   n/a      1.18           1.36        13.6           2.20         2.30     20.2       4.01     25.3             5.68           0.532
empty_down_loop         ns      2.21      38.3       38.6      4.46     25.2   n/a      1.05           1.38        13.4           2.20         2.28     20.0       4.10     25.3             4.85           0.534
empty_down_loop2        ns      2.16      45.6       46.1      4.29     25.2   n/a      4.29           0.534       15.7           1.68         3.59     32.7       5.33     25.0             6.05           0.532
empty_do_loop           ns      3.21      43.5       43.2      4.40     27.2   n/a      1.03           1.37        13.4           2.16         2.32     19.8       5.37     16.5             4.89           0.534
date_now                ns     41.0      117        117       35.2      79.2   n/a     38.5           35.2         82.4          63.1         39.3     143        21.9     154              29.9           23.7
date_parse              µs      1.40       3.12       3.28     2.12       n/a  n/a      1.50           1.50         7.56          7.69         1.53      8.37      2.82      3.36            3.86           3.64
prop_read               ns     11.4      183        185       18.3     129     n/a      9.73           2.99        61.9          12.5         11.6     123        27.2     115              20.3            1.13
prop_write              ns      7.04     109        147        9.35    102     n/a      6.13           1.89        47.2           8.90         9.02     94.8      16.4     106              16.0            0.537
prop_update             ns      6.95     225        272       28.5     181     n/a      6.84           1.58        84.4          17.9         18.5     208        26.7     178              38.1            1.55
prop_create             ns    235       2516       2276      521      3070     n/a    442            307         1171           736          363      2701       569       828             223             87.2
prop_clone              ns     97.1     3325       3309      173      1387     n/a     94.2           99.0       1375          1348          383      2231       766      4975              26.3           20.2
prop_delete             ns    576       4897       4890     1055      6766     n/a    625            594         2220          2364          866      3556      1109      7106             484            390
array_read              ns     25.9      379        391       56.3     234     n/a     22.4            7.04       138            24.3         24.9     283        60.9     311              71.3            4.46
array_write             ns     16.4      223        226       23.9     217     n/a     13.7            7.03       109            15.1         21.2     612        31.5     253              61.6            1.33
array_update            ns     15.2      464        487       78.5     327     n/a     15.4           12.0        165            37.2         58.7     584        61.8     579             126              3.15
array_prop_create       µs      6.39      96.7      105       21.4      45.9   n/a      7.54           4.44        26.0          10.1          8.43     90.9      12.0      52.5            13.4            1.82
array_slice             ns    500      33504      33518     2107      9961     n/a   1928           1869        20813         21367         1225     27256     10156       629             119             90.3
array_length_read       ns      8.16     157        178       17.6     109     n/a      9.34           3.03        68.9          12.2         11.6     114        26.3     114              20.3            2.65
array_length_decr       µs      6.03      97.4      103       57.3      59.6   n/a      6.63           4.57        60.6          52.2         14.4      83.5      20.9      65.1            25.0           17.0
array_hole_length_decr  µs     11.5      113        120       58.6     102     n/a      6.55           4.49        86.0          72.2         43.4     137        44.3      64.7            25.3           17.0
array_push              µs      6.02      82.1       85.1     12.2      66.9   n/a      5.84           1.64        36.9          32.5          6.79     63.1      11.2      55.1             7.39           0.919
array_pop               µs      5.06      64.5       68.5     27.9      78.7   n/a      5.09           2.19        67.7          57.4         14.7      66.4      19.8      63.5             8.40           1.21
typed_array_read        ns     40.1      383        399       77.0     281     n/a     38.4            6.97       153            70.0         61.3     281        62.2     354              76.7            4.63
typed_array_write       ns     26.8      248        379       89.1     452     n/a     25.7            8.94       141            57.8         48.5     620        54.8     368              66.4            1.33
arguments_read          ns    149       3250       3314      209      1682     n/a    166             19.3        842           157          125          n/a    280      1054             191             25.4
arguments_strict_read   ns    150       3209       3334      211      1701     n/a    169             19.5        564           149          129          n/a    231      1045             194             30.6
global_read             ns     10.7      162        165       17.7      82.8   n/a      9.67           2.96        44.9           8.01         8.98    105        26.1     115              16.0            0.685
global_write            ns      6.46     223        223       15.6     129     n/a      6.76           5.39        48.5          26.7          6.76    137        14.3     128              15.3            0.795
global_write_strict     ns      6.47     274        306       15.6     124     n/a      6.70           5.48        48.8          26.8          6.75    138        14.5     127              15.2            0.798
local_destruct          ns     78.2      536        761      112      1909     n/a     91.3           64.6        579           285          132      3848       188      3764             189              7.37
global_destruct         ns     99.7      819       1075      104      1950     n/a     84.5           75.4        507           304          119      1295       168      3874             188             13.0
global_destruct_strict  ns     98.2      984       1200      102      1915     n/a     83.3           74.8        509           322          119      1277       168      3896             190             13.5
global_func_call        ns     16.3      292        292       66.2     234     n/a     17.3            3.00       174            63.8         26.9     223        57.5     263              67.5            0.495
func_call               ns     14.6      240        237       61.6     229     n/a     14.6            2.99       171            60.4         26.3     180        57.8     214              65.6            0.474
func_closure_call       ns     13.7      242        240       70.2     284     n/a     16.7           19.5        172            62.5         30.9     192        61.6     245              61.7            9.51
int_arith               µs      3.35      69.0       77.4      7.74     36.7   n/a      3.83           1.41        26.5           3.27         4.11     41.5       9.22     42.0             9.28           0.336
float_arith             µs      4.05     113        130        9.32     46.2   n/a      4.08           1.44        30.7           4.54         6.31     58.4      12.1      56.7            16.3            0.712
map_set_string          µs     88.2      378        388       93.2     500     n/a     99.1           63.9        386           283          138       464       130       440              55.2           20.5
map_set_int             µs     59.3      235        252       68.4     384     n/a     60.5           45.9        219           140           66.7    4543        76.8     305              54.7           16.0
map_set_bigint          µs     82.1      380        385      134          n/a  n/a     82.4           52.8        309           204           85.2    8649        82.2     450             108             71.4
map_delete              µs    105        410        424       99.1     642     n/a    110             76.0        377           287          157          n/a    128       470              57.1           23.9
weak_map_set            µs     59.3   189695     218035     2224       181     n/a     60.3           81.7        137            91.8         54.8        n/a     45.5     206              39.0           17.7
weak_map_delete         µs    109      35575      11280      118       520     n/a    154            136          330           201           91.4        n/a    108       451              81.1           34.4
array_for               ns    502       6222       7104      838      4233     n/a    428            131         2776           470          459      4693      1126      5461            1318             98.0
array_for_in            ns    638      20191      21888     3244      9363     n/a    787            737         8053          7626         2665     12334      3467      6542            1374           1163
array_for_of            ns    364       4687       6165      842      5401     n/a    384            272         4265           907          856      4857      1368     52564            2332            259
math_min                µs     15.0       96.7      109       24.1      78.1   n/a     13.9            1.47        65.8          45.4         16.0      84.0      15.7     118              17.0            0.279
regexp_ascii            µs     95.7      799        798      154       394     n/a     96.0           59.7        250           201          138      1028       109       394              41.6           26.5
regexp_utf16            µs    103        810        835      190       387     n/a    113             76.9        254           208          162      1053       127       389              42.1           26.2
regexp_replace          µs    122        775        811      263       458     n/a    147             96.4        441           465          245      5178       592      1830              81.1           60.9
string_length           ns      9.76     212        319       17.6     107     n/a      8.63           2.88        79.1          57.2         10.0     109        26.5     113              24.9            2.68
string_build1           µs      5.87      61.6       69.0     25.2     104     n/a      5.86           5.01        31.0          22.0          9.33    107        11.3      49.4            10.8            2.22
string_build1x          µs      5.87      61.3       68.8     25.3     104     n/a      5.86           5.00        30.6          21.9          9.26    107        11.3      47.1            10.7            2.20
string_build2c          µs      6.17      61.1       68.7     25.4     149     n/a      5.71           5.96        31.8          23.1          9.29    122        13.2      49.6            10.3            2.18
string_build2           µs      6.04      61.9       69.4     25.1     104     n/a      5.80           5.03        61.5          60.1         11.6     116        36.8      49.7            11.0            2.23
string_build3           µs      6.77      69.8       77.3     20.5     105     n/a     10.9            8.65        56.5          55.5         25.3     114        25.8      47.4            11.7            2.21
string_build4           µs     25.3       67.2       74.7     27.2     113     n/a     24.1            5.00        64.6          57.2         33.9     119        37.9      55.9            11.0            2.22
string_build_large1     µs    141       1270       1396      489     94620     n/a    129            147         1387          1250          186     26320       688      1004             218            153
string_build_large2     µs    159       1506       1666      406     94079     n/a    222            159         1408          1388          706     27097       693       980             250            144
string_concat           ns    195       1438       1456     1468      1782     n/a    255            245         1001          1015          557      3610       590      3694             187            166
string_array_join       ns    204       1429       1461      548       752     n/a    183            149          863           847          326      1768       589       528             241            234
string_template         ns    124        664        646     1079      1431     n/a    392            234          759           744          301      2748       350       976             273            198
int_to_string           ns     35.0      205        207       75.1     212     n/a     53.0           33.5        165           156           66.4     272        60.5     115              35.1            9.87
int_toString            ns     49.0      352        353       93.5     270     n/a     68.9           34.7        279           287           73.5     371        83.3     338              44.0           14.1
float_to_string         ns    104        445        443      236       245     n/a     98.8          102          655           632          147       879       402       400             124             84.3
float_toString          ns    115        456        452      245       311     n/a    114            100          771           783          144      1002       418       642             132             89.3
float_toFixed           ns    183       1503       1497      392       439     n/a    187            158          486           492          192       692       189       645             235            178
float_toPrecision       ns    180        567        568     1391       533     n/a    190            155          528           535          227       733       220       702             169            123
float_toExponential     ns    181        549        546     1413       551     n/a    207            171          541           550          231       733       223       685             171            121
string_to_int           ns      9.66      85.3      110       49.4      56.2   n/a     13.7            1.38       113           102           47.2     156        55.8      57.3            13.7            3.47
string_to_float         ns     11.5      113        118       49.8      72.3   n/a     17.4            3.50       153           140           90.8     176        69.6      76.1            28.3           18.5
bigint32_arith          µs      6.75     156        163      103       156     n/a      6.94           1.40        66.2          56.0         32.9      97.8      17.5     101              19.2           20.5
bigint64_arith          µs      7.48     155        163       98.2     159     n/a      7.21           1.58        83.9          75.2         43.8     168        25.2     100              22.1            9.27
bigint256_arith         µs     53.2      168        173      110       169     n/a     65.9           52.4        150           140           98.0     288        58.6     175              36.7           21.8
```

<!-- END jsbench Micro.time -->

## Missing results

<!-- BEGIN jsbench missing -->

- otto in V8 benchmark suite v7 (RegExp): `regexp.js: Line 1096:7 Invalid regular expression: re2: Invalid (?=) <lookahead> (and 1 more errors)`
- modernc.org/jit/js (JIT) in V8 benchmark suite v7 (DeltaBlue): `1/3 rounds missing: exit status 2`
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
| date | 2026-12-24T03:19:07+09:00 | 2026-12-24T03:31:57+09:00 |
| os | macOS 27.3.1 | macOS 27.3.1 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.7.0-alpha.0.20261223181216-eeba3092318c | v0.7.0-alpha.0.20261223181216-eeba3092318c |
| github.com/dop251/goja | v0.0.0-20261220122146-9812e7653544 | v0.0.0-20261220122146-9812e7653544 |
| github.com/grafana/sobek | v0.0.0-20261214135830-32fe722227d3 | v0.0.0-20261214135830-32fe722227d3 |
| github.com/MoeForge/moejs | v0.1.1 | v0.1.1 |
| github.com/nooga/paserati | v0.10.1 | v0.10.1 |
| github.com/robertkrimen/otto | v0.5.1 | v0.5.1 |
| github.com/go-quickjs/go-quickjs | v0.48.0 | v0.48.0 |
| modernc.org/quickjs | v0.28.0 | v0.28.0 |
| modernc.org/jit/js | v0.8.0 | v0.8.0 |
| github.com/liustack/beastjs | v0.36.4 | v0.36.4 |
| github.com/fastschema/qjs | v0.0.6 | v0.0.6 |
| github.com/bellard/quickjs | v0.0.0-20260604125329-3d5e064e9dd6 | v0.0.0-20260604125329-3d5e064e9dd6 |
| github.com/goccy/go-spidermonkey | v0.5.0 | v0.5.0 |
| github.com/tommie/v8go | v0.46.0 | v0.46.0 |
| rounds | 3 | 3 |
| benchtime | 1s | 200ms |
| load-start | 5.89 5.48 5.00 | 4.98 4.38 4.45 |
| load-end | 4.98 4.38 4.45 | 3.95 3.75 3.85 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
