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
                                                           go-quickjs     go-quickjs  modernc.org/                  QuickJS  v8go           v8go
Benchmark     Ekuma  goja   Sobek  moejs  Paserati  otto   (interpreter)  (JIT)       quickjs       BeastJS  QJS    (C)      (interpreter)  (JIT)
Richards      1.00    7.41   7.39  1.26    6.90     42.2   1.05           0.210        5.92         1.22      6.51   2.05    1.38           0.0398
DeltaBlue     1.00    7.57   8.03  2.09    8.12     68.7   1.24           0.209        7.71         1.69      7.07   2.18    1.56           0.0200
Encrypt       1.00   14.3   13.4   1.57    6.12     57.3   0.945          0.209        7.32         1.18       n/a   1.99    1.77           0.0408
Decrypt       1.00   14.0   16.0   2.26    6.38     61.6   0.988          0.261        8.59         1.56       n/a   2.20    1.88           0.0392
RayTrace      1.00   14.9   15.0   1.63   11.2      49.1   1.11           0.389        8.90         1.53     11.2    2.43    1.27           0.0406
Earley        1.00    8.34   8.38  1.23    5.57     45.7   1.27           0.721        6.76         1.50       n/a   1.95    0.767          0.0483
Boyer         1.00    9.70   9.72  1.31    9.31     70.6   0.910          0.445        7.71         0.981      n/a   1.73    0.984          0.0652
RegExp        1.00   17.4   23.2   2.19    9.33       n/a  1.08           0.847       19.1          2.09     44.5   12.5     0.924          0.350
Splay         1.00   11.1   10.5   1.26    4.69     32.5   1.49           0.851        4.24         0.927     5.29   1.42    0.818          0.147
NavierStokes  1.00   19.1   21.3   1.38    7.50     94.2   0.985          0.256        6.68         1.24     12.0    2.18    2.43           0.163
Geomean       1.00   11.7   12.3   1.57    7.28     55.5   1.09           0.375        7.69         1.35     10.6    2.40    1.29           0.0651
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                          go-quickjs     go-quickjs  modernc.org/                    QuickJS  v8go           v8go
Benchmark     Unit  Ekuma   goja    Sobek    moejs    Paserati  otto      (interpreter)  (JIT)       quickjs       BeastJS  QJS      (C)      (interpreter)  (JIT)
Richards      ms      1.35    10.0     9.98     1.70     9.32      57.1      1.42          0.283        7.99         1.64      8.80     2.76    1.87           0.0538
DeltaBlue     ms      1.94    14.7    15.6      4.06    15.7      133        2.40          0.405       14.9          3.28     13.7      4.23    3.03           0.0388
Encrypt       ms      1.87    26.7    25.0      2.94    11.4      107        1.77          0.390       13.7          2.21       n/a     3.73    3.31           0.0762
Decrypt       ms     33.6    470     538       75.9    215       2070       33.2           8.77       289           52.6        n/a    73.9    63.3            1.32
RayTrace      ms      9.00   134     135       14.7    100        442       10.0           3.50        80.1         13.7     101       21.9    11.4            0.366
Earley        ms      2.06    17.2    17.2      2.53    11.5       93.9      2.62          1.48        13.9          3.08       n/a     4.01    1.58           0.0993
Boyer         ms     33.0    320     320       43.2    307       2325       30.0          14.7        254           32.3        n/a    57.2    32.4            2.15
RegExp        ms     13.6    236     316       29.8    127           n/a    14.6          11.5        260           28.4     605      170      12.6            4.76
Splay         µs    797     8877    8401     1002     3739      25926     1186           679         3384          739      4218     1130     652            117
NavierStokes  ms     20.5    392     436       28.3    154       1933       20.2           5.25       137           25.5     247       44.8    49.9            3.34
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                         go-quickjs     go-quickjs  modernc.org/                   QuickJS  v8go           v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS     (C)      (interpreter)  (JIT)
empty_loop              1.00     17.0     17.1    1.84     8.56    n/a   0.486          0.575        5.97         1.03       8.87   3.98    2.49           0.244
empty_down_loop         1.00     16.8     16.6    1.82     9.81    n/a   0.497          0.564        5.61         0.938      8.20   1.75    2.10           0.256
empty_down_loop2        1.00     14.0     13.5    1.23     6.84    n/a   1.22           0.391        5.36         1.03       9.51   1.97    2.32           0.164
empty_do_loop           1.00     18.6     19.2    1.89    11.2     n/a   0.463          0.582        7.04         0.981      8.77   2.25    2.05           0.227
date_now                1.00      3.00     3.07   0.914    2.13    n/a   0.948          0.903        2.33         0.986      3.90   0.652   0.776          0.657
date_parse              1.00      2.50     2.51   1.61      n/a    n/a   2.18           2.19         7.79         1.11       6.13   2.11    2.86           2.68
prop_read               1.00     18.0     18.2    1.82    11.3     n/a   0.821          0.262        7.44         1.01      10.5    2.29    1.79           0.0949
prop_write              1.00     18.8     19.0    1.24    12.7     n/a   0.800          0.388        8.05         1.18      13.3    2.55    2.21           0.0722
prop_update             1.00     17.6     17.8    1.80    11.0     n/a   0.441          0.100        6.34         1.17      13.0    1.74    2.71           0.114
prop_create             1.00     12.1     10.4    2.24    12.6     n/a   1.92           1.41         7.31         1.45      10.8    2.35    0.889          0.358
prop_clone              1.00     36.6     26.6    1.32    10.6     n/a   0.719          0.787       18.6          2.57      15.9   11.2     0.202          0.136
prop_delete             1.00     12.6     11.7    2.44    17.3     n/a   1.47           1.91         9.35         1.83       7.62   2.41    1.06           0.854
array_read              1.00     15.5     17.5    1.84     8.03    n/a   1.17           0.259        6.72         0.872     10.4    2.19    2.52           0.173
array_write             1.00     11.7     11.9    1.27    11.3     n/a   0.722          0.372        6.98         1.11      32.2    1.66    3.25           0.0701
array_update            1.00     19.4     25.6    3.10    10.9     n/a   0.552          0.392        6.78         1.87      19.1    2.11    4.19           0.117
array_prop_create       1.00     18.5     16.9    3.32     7.01    n/a   1.20           0.893        3.96         1.24      13.3    1.72    1.99           0.267
array_slice             1.00     53.2     59.3    4.05    16.7     n/a   3.84           3.50        81.2          1.75      38.1   14.7     0.170          0.130
array_length_read       1.00     16.8     16.9    1.64     9.36    n/a   0.945          0.275        7.42         1.10      10.6    2.45    1.88           0.269
array_length_decr       1.00     14.5     13.8    6.98     7.05    n/a   0.827          0.671       13.5          1.79      11.4    3.15    3.70           2.31
array_hole_length_decr  1.00      8.26     8.00   3.72     5.85    n/a   0.449          0.363       12.5          8.02       9.03   2.80    1.57           1.07
array_push              1.00     13.2     13.5    1.79    11.8     n/a   0.829          0.376        6.10         0.855      7.62   1.35    0.875          0.109
array_pop               1.00     12.0     12.2    4.61    12.9     n/a   1.47           0.568       22.7          2.54      11.4    3.24    1.33           0.193
typed_array_read        1.00      7.68     7.84   1.44     4.99    n/a   0.704          0.141        6.14         1.17       5.53   1.19    1.49           0.102
typed_array_write       1.00     15.8     17.4    3.79    18.1     n/a   0.994          0.367        7.95         1.78      22.4    2.00    2.69           0.0527
arguments_read          1.00     24.8     25.0    1.39    14.0     n/a   1.26           0.111       10.2          0.824       n/a   1.88    1.31           0.172
arguments_strict_read   1.00     22.8     22.4    1.31    13.3     n/a   1.01           0.103        7.17         0.774       n/a   1.84    1.25           0.157
global_read             1.00     15.5     14.6    1.56     7.02    n/a   0.871          0.259        4.95         0.785      9.01   2.76    1.46           0.0628
global_write            1.00     37.8     36.7    2.31    19.4     n/a   0.980          0.968       11.0          1.05      22.3    2.15    2.32           0.123
global_write_strict     1.00     45.8     51.5    2.33    18.4     n/a   2.05           0.918       10.3          0.940     19.5    2.02    2.13           0.159
local_destruct          1.00     11.1     11.0    1.72    27.0     n/a   1.37           1.23        16.2          1.66      49.0    3.11    3.02           0.100
global_destruct         1.00     12.2     11.9    1.15    20.9     n/a   0.980          1.02        10.6          1.34      12.7    1.69    1.97           0.128
global_destruct_strict  1.00     12.0     12.9    1.04    20.0     n/a   1.73           0.946       13.6          1.08      12.2    2.05    2.04           0.136
global_func_call        1.00      9.39     9.51   2.09     7.81    n/a   0.574          0.0991       9.51         0.895      7.27   1.86    2.11           0.0387
func_call               1.00     10.5     10.6    2.66     9.74    n/a   0.641          0.978       12.1          1.16       7.58   2.46    2.83           0.0190
func_closure_call       1.00      8.38     8.66   2.95     9.22    n/a   2.80           0.831        9.30         0.986      6.34   2.06    2.07           0.323
int_arith               1.00     18.2     18.6    1.81     8.23    n/a   0.819          0.324        6.76         0.920      9.57   2.13    2.18           0.0790
float_arith             1.00     19.3     19.5    1.35     6.27    n/a   0.722          0.207        4.90         0.871      8.24   1.74    2.41           0.103
map_set_string          1.00      3.89     4.15   0.927    4.53    n/a   1.06           0.812        4.27         1.15       5.00   1.23    0.506          0.153
map_set_int             1.00      4.60     4.06   1.16     6.56    n/a   1.10           0.823        3.97         0.897     66.6    1.42    0.818          0.197
map_set_bigint          1.00      4.01     4.20   1.39      n/a    n/a   0.986          0.689        5.03         0.867     85.9    0.802   1.06           0.699
map_delete              1.00      3.10     3.55   0.981    5.61    n/a   1.25           0.840        3.95         1.30        n/a   0.902   0.415          0.176
weak_map_set            1.00   2560     2351     26.6      2.82    n/a   1.16           1.43         3.22         0.829       n/a   0.644   0.587          0.267
weak_map_delete         1.00     34.2     35.7    1.04     4.36    n/a   1.50           1.59         3.89         0.688       n/a   0.845   0.674          0.271
array_for               1.00     13.6     13.5    1.59     7.70    n/a   0.808          0.291        5.89         0.844      8.93   2.07    2.29           0.185
array_for_in            1.00     16.4     17.4    2.50     7.19    n/a   0.531          0.578       11.8          1.83       8.00   2.29    0.950          0.802
array_for_of            1.00      7.30     7.37   0.979    6.17    n/a   0.457          0.326       12.2          1.04       5.55   2.02    2.99           0.323
math_min                1.00      7.91     7.65   1.68     5.27    n/a   1.01           0.104        5.85         1.13       5.91   1.16    1.20           0.0191
regexp_ascii            1.00      9.75     8.80   1.66     4.71    n/a   1.03           1.02         3.56         1.33       9.85   1.07    0.390          0.248
regexp_utf16            1.00     17.2     10.6    3.34     4.32    n/a   1.35           1.35         3.83         1.77      10.6    1.25    0.378          0.264
regexp_replace          1.00      7.61     7.44   2.30     3.84    n/a   1.28           1.10        12.5          2.13      41.9    4.85    0.634          0.492
string_length           1.00     27.7     27.8    1.47     8.66    n/a   0.766          0.242       10.8          0.808      9.05   2.20    2.20           0.166
string_build1           1.00     11.0     11.6    4.13    18.3     n/a   2.04           2.00         5.14         1.56      15.7    1.74    1.56           0.323
string_build1x          1.00     10.9     10.9    4.25    18.6     n/a   3.98           1.97         5.16         1.38      15.6    1.72    1.53           0.319
string_build2c          1.00     10.1     10.2    3.98    26.4     n/a   1.84           1.88         4.87         1.30      16.8    1.90    1.42           0.297
string_build2           1.00     11.1     11.1    4.81    18.8     n/a   4.05           2.03        13.3          1.85      17.2    5.41    1.59           0.324
string_build3           1.00     11.5     11.5    3.09    18.0     n/a   4.26           3.22        12.7          3.49      15.1    3.46    1.55           0.299
string_build4           1.00      2.98     3.00   1.12     4.83    n/a   1.05           0.480        3.75         1.35       4.52   1.66    0.440          0.115
string_build_large1     1.00      4.77     4.67   1.90   470       n/a   0.911          1.11         7.32         0.633     82.1    2.12    0.623          0.427
string_build_large2     1.00      9.24    11.4    2.43   664       n/a   2.69           2.32        11.5          3.54     134      3.52    1.21           0.714
string_concat           1.00      7.36     7.77   6.54     7.09    n/a   6.61           6.86         8.43         2.10      13.8    2.38    0.741          0.653
string_array_join       1.00      7.09     9.52   3.02     3.17    n/a   3.70           3.77         8.84         1.39       7.37   2.52    0.974          0.919
string_template         1.00      6.20     6.30  11.7     13.6     n/a   3.55           4.98        17.8          4.89      26.4    3.24    2.15           1.11
int_to_string           1.00      5.77     5.97   2.08     5.41    n/a   2.02           1.54         6.92         1.72       7.12   1.64    0.952          0.272
int_toString            1.00      6.99     6.93   1.93     5.29    n/a   1.52           1.18         9.57         1.59       7.28   1.62    0.951          0.304
float_to_string         1.00      3.74     3.79   1.87     1.83    n/a   1.41           1.20         6.36         1.11       6.63   3.32    1.04           0.627
float_toString          1.00      3.17     3.15   1.75     2.12    n/a   1.28           0.931        7.23         0.966      7.30   2.82    0.901          0.620
float_toFixed           1.00      7.99     7.93   2.28     2.27    n/a   1.03           1.03         6.27         1.27       3.64   0.983   1.19           0.898
float_toPrecision       1.00      3.11     3.68   8.60     2.54    n/a   0.967          0.765        3.55         1.06       3.43   2.29    1.21           0.580
float_toExponential     1.00      2.79     2.79   7.41     2.74    n/a   1.09           1.10         4.09         1.17       3.58   1.10    1.15           0.626
string_to_int           1.00     12.3     12.7    5.77     6.40    n/a   1.64           0.155       16.6          5.87      17.1    6.00    1.52           0.373
string_to_float         1.00     10.4     13.3    4.25     6.04    n/a   2.52           0.298       15.5          7.76      16.1    6.13    2.59           1.72
bigint32_arith          1.00     22.7     21.9   13.5     20.7     n/a   0.871          0.171       10.2          3.87      12.6    2.79    2.95           0.437
bigint64_arith          1.00      9.55    10.7    6.03    10.5     n/a   0.422          0.0841       6.06         2.28       9.32   1.43    1.23           1.08
bigint256_arith         1.00      3.81     3.93   2.33     3.63    n/a   1.41           1.09         3.92         2.85       5.24   1.10    0.660          0.397
Geomean                 1.00     11.5     11.7    2.36     9.10    n/a   1.18           0.666        7.63         1.40      11.8    2.09    1.35           0.253
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                      go-quickjs     go-quickjs  modernc.org/                     QuickJS   v8go           v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati   otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS       (C)       (interpreter)  (JIT)
empty_loop              ns      2.47      41.9       42.1      4.55      21.1   n/a      1.20           1.42        14.7          2.55     21.9       9.82     6.13          0.601
empty_down_loop         ns      2.52      42.3       41.7      4.57      24.7   n/a      1.25           1.42        14.1          2.36     20.6       4.41     5.29          0.645
empty_down_loop2        ns      3.62      50.6       48.9      4.44      24.8   n/a      4.43           1.42        19.4          3.73     34.4       7.11     8.40          0.593
empty_do_loop           ns      2.46      45.8       47.2      4.63      27.6   n/a      1.14           1.43        17.3          2.41     21.6       5.52     5.04          0.557
date_now                ns     40.8      123        125       37.3       86.9   n/a     38.7           36.9         95.0         40.2     159        26.6     31.7          26.8
date_parse              µs      1.42       3.55       3.56     2.29        n/a  n/a      3.10           3.11        11.0          1.57      8.70      2.99     4.06          3.81
prop_read               ns     11.9      216        218       21.8      136     n/a      9.81           3.13        88.8         12.1     126        27.4     21.4           1.13
prop_write              ns      7.89     148        150        9.76     100     n/a      6.31           3.06        63.5          9.29    105        20.1     17.4           0.569
prop_update             ns     16.5      290        293       29.8      182     n/a      7.27           1.65       105           19.3     214        28.8     44.7           1.88
prop_create             ns    259       3134       2706      580       3259     n/a    497            367         1895          376      2798       608      231            93.0
prop_clone              ns    155       5659       4120      204       1636     n/a    111            122         2879          398      2452      1733       31.2          21.1
prop_delete             ns    485       6105       5671     1182       8389     n/a    714            927         4532          886      3693      1168      513           414
array_read              ns     29.9      463        523       54.9      240     n/a     35.0            7.73       200           26.0     310        65.4     75.2           5.16
array_write             ns     20.0      233        237       25.3      225     n/a     14.4            7.43       140           22.2     643        33.2     64.9           1.40
array_update            ns     31.7      617        814       98.3      345     n/a     17.5           12.4        215           59.5     607        66.9    133             3.72
array_prop_create       µs      7.02     130        119       23.3       49.3   n/a      8.43           6.27        27.8          8.68     93.2      12.1     14.0           1.88
array_slice             ns    722      38404      42771     2920      12047     n/a   2772           2524        58616         1260     27511     10575      123            93.9
array_length_read       ns     11.2      188        189       18.3      105     n/a     10.6            3.07        83.0         12.3     119        27.4     21.0           3.00
array_length_decr       µs      8.90     129        123       62.2       62.8   n/a      7.36           5.97       121           15.9     101        28.0     32.9          20.5
array_hole_length_decr  µs     17.3      143        139       64.4      101     n/a      7.78           6.28       217          139       156        48.5     27.2          18.5
array_push              µs      8.76     116        118       15.6      104     n/a      7.26           3.29        53.4          7.49     66.7      11.9      7.67          0.955
array_pop               µs      6.65      79.9       81.1     30.7       85.7   n/a      9.80           3.77       151           16.9      75.5      21.6      8.85          1.28
typed_array_read        ns     56.2      432        441       81.0      280     n/a     39.6            7.92       345           65.7     311        67.0     83.8           5.72
typed_array_write       ns     28.7      454        498      109        519     n/a     28.5           10.5        228           51.2     643        57.5     77.0           1.51
arguments_read          ns    164       4061       4092      227       2288     n/a    206             18.2       1674          135          n/a    308      214            28.1
arguments_strict_read   ns    172       3929       3852      226       2297     n/a    173             17.8       1236          133          n/a    317      215            27.0
global_read             ns     11.9      184        174       18.5       83.3   n/a     10.3            3.08        58.8          9.32    107        32.7     17.3           0.745
global_write            ns      7.03     266        258       16.2      137     n/a      6.89           6.80        77.5          7.35    156        15.1     16.3           0.867
global_write_strict     ns      7.31     335        376       17.0      134     n/a     15.0            6.71        74.9          6.87    142        14.7     15.6           1.16
local_destruct          ns     83.4      927        918      144       2249     n/a    114            103         1354          139      4086       260      252             8.38
global_destruct         ns    111       1358       1324      128       2318     n/a    109            113         1173          149      1407       187      218            14.3
global_destruct_strict  ns    122       1473       1577      128       2450     n/a    212            116         1670          133      1495       251      249            16.6
global_func_call        ns     32.2      303        306       67.5      252     n/a     18.5            3.19       306           28.8     234        60.0     67.9           1.25
func_call               ns     24.4      257        258       64.7      237     n/a     15.6           23.8        296           28.2     185        59.9     68.9           0.464
func_closure_call       ns     31.8      266        275       93.6      293     n/a     88.9           26.4        296           31.3     201        65.5     65.8          10.3
int_arith               µs      4.49      81.8       83.5      8.13      36.9   n/a      3.67           1.45        30.3          4.13     42.9       9.54     9.77          0.354
float_arith             µs      7.22     139        141        9.72      45.2   n/a      5.21           1.49        35.4          6.29     59.5      12.5     17.4           0.747
map_set_string          µs    124        483        514      115        561     n/a    131            101          529          143       620       152       62.8          19.0
map_set_int             µs     76.5      352        311       88.9      501     n/a     83.7           62.9        303           68.6    5089       109       62.5          15.1
map_set_bigint          µs    107        428        448      149           n/a  n/a    105             73.7        537           92.7    9179        85.6    113            74.7
map_delete              µs    153        474        542      150        857     n/a    191            128          603          199          n/a    138       63.5          27.0
weak_map_set            µs     74.1   189597     174076     1973        209     n/a     86.0          106          238           61.4        n/a     47.7     43.4          19.8
weak_map_delete         µs    138       4716       4925      143        601     n/a    207            219          536           94.9        n/a    117       93.0          37.3
array_for               ns    565       7714       7633      901       4351     n/a    457            165         3332          477      5047      1170     1294           105
array_for_in            µs      1.54      25.2       26.8      3.85      11.1   n/a      0.817          0.889       18.2          2.81     12.3       3.53     1.46          1.24
array_for_of            ns    869       6341       6405      851       5365     n/a    397            283        10573          904      4826      1756     2595           281
math_min                µs     14.7      116        113       24.7       77.6   n/a     14.9            1.53        86.0         16.6      86.9      17.1     17.6           0.281
regexp_ascii            µs    106       1037        936      176        501     n/a    109            108          379          141      1048       114       41.5          26.3
regexp_utf16            µs    109       1869       1154      363        470     n/a    147            147          417          193      1154       136       41.2          28.7
regexp_replace          µs    128        976        953      295        492     n/a    164            142         1608          273      5373       622       81.3          63.0
string_length           ns     12.6      347        350       18.4      109     n/a      9.61           3.04       136           10.1     114        27.6     27.7           2.08
string_build1           µs      7.12      78.1       82.3     29.4      130     n/a     14.5           14.2         36.6         11.1     111        12.4     11.1           2.30
string_build1x          µs      7.15      78.2       77.7     30.4      133     n/a     28.5           14.1         36.9          9.88    111        12.3     10.9           2.28
string_build2c          µs      7.67      77.5       78.4     30.5      203     n/a     14.1           14.4         37.3          9.96    129        14.6     10.9           2.28
string_build2           µs      7.09      78.3       78.9     34.1      133     n/a     28.7           14.4         94.0         13.1     122        38.3     11.3           2.29
string_build3           µs      7.80      89.8       89.5     24.1      141     n/a     33.2           25.1         98.9         27.2     118        27.0     12.1           2.33
string_build4           µs     28.5       85.1       85.4     31.8      138     n/a     29.8           13.7        107           38.4     129        47.2     12.6           3.28
string_build_large1     µs    353       1685       1649      669     165815     n/a    322            391         2587          224     29005       750      220           151
string_build_large2     µs    211       1951       2411      512     140246     n/a    569            491         2437          747     28358       743      256           151
string_concat           ns    262       1931       2037     1714       1859     n/a   1732           1800         2211          550      3618       625      194           171
string_array_join       ns    246       1742       2339      743        780     n/a    910            927         2171          342      1811       620      239           226
string_template         ns    118        728        740     1379       1597     n/a    417            586         2094          575      3100       381      252           130
int_to_string           ns     39.9      230        238       83.0      216     n/a     80.5           61.5        276           68.5     284        65.6     38.0          10.9
int_toString            ns     53.4      374        370      103        283     n/a     81.2           63.3        511           84.7     389        86.8     50.8          16.2
float_to_string         ns    138        515        522      257        252     n/a    194            166          876          153       912       457      143            86.3
float_toString          ns    154        488        485      269        326     n/a    196            143         1112          148      1123       433      139            95.4
float_toFixed           ns    204       1630       1617      464        462     n/a    211            209         1279          258       742       200      243           183
float_toPrecision       ns    234        729        863     2017        596     n/a    227            179          832          249       805       536      284           136
float_toExponential     ns    216        602        603     1599        592     n/a    234            237          884          253       772       238      249           135
string_to_int           ns      9.73     120        124       56.1       62.3   n/a     16.0            1.51       162           57.1     166        58.3     14.8           3.63
string_to_float         ns     12.2      128        162       51.9       73.8   n/a     30.8            3.65       189           94.9     196        74.9     31.6          21.1
bigint32_arith          µs      8.70     198        190      117        180     n/a      7.57           1.49        88.9         33.6     110        24.2     25.6           3.80
bigint64_arith          µs     20.1      192        216      121        211     n/a      8.48           1.69       122           45.9     187        28.8     24.7          21.8
bigint256_arith         µs     55.5      211        218      129        201     n/a     78.4           60.7        217          158       290        61.0     36.6          22.0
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
| date | 2026-12-07T02:13:43+09:00 | 2026-12-07T02:17:38+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.5.0-alpha.0.20261206171042-1b1c223d2a09 | v0.5.0-alpha.0.20261206171042-1b1c223d2a09 |
| github.com/dop251/goja | v0.0.0-20261203221755-2444fb574d84 | v0.0.0-20261203221755-2444fb574d84 |
| github.com/grafana/sobek | v0.0.0-20261125131616-0e687e3d4abf | v0.0.0-20261125131616-0e687e3d4abf |
| github.com/MoeForge/moejs | v0.1.1 | v0.1.1 |
| github.com/nooga/paserati | v0.10.1 | v0.10.1 |
| github.com/robertkrimen/otto | v0.5.1 | v0.5.1 |
| github.com/go-quickjs/go-quickjs | v0.46.0 | v0.46.0 |
| modernc.org/quickjs | v0.27.0 | v0.27.0 |
| github.com/liustack/beastjs | v0.36.0 | v0.36.0 |
| github.com/fastschema/qjs | v0.0.6 | v0.0.6 |
| github.com/bellard/quickjs | v0.0.0-20260604125329-3d5e064e9dd6 | v0.0.0-20260604125329-3d5e064e9dd6 |
| github.com/tommie/v8go | v0.45.0 | v0.45.0 |
| rounds | 1 | 1 |
| benchtime | 1s | 200ms |
| load-start | 6.17 6.31 6.31 | 11.07 8.26 7.13 |
| load-end | 11.07 8.26 7.13 | 7.98 8.70 7.91 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
