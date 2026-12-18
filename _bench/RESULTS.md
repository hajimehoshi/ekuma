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
Benchmark     Ekuma  goja   Sobek  moejs  Paserati  otto    (interpreter)  (JIT)       quickjs       BeastJS  QJS    (C)      go-spidermonkey  (interpreter)  (JIT)
Richards      1.00    8.39  10.0   1.41    9.02      52.0   1.30           0.258        4.91         1.25      6.31   2.59    12.7             1.42           0.0428
DeltaBlue     1.00    7.25   8.02  1.52    6.89      58.5   1.20           0.251        5.02         2.75      6.95   2.10     7.84            1.66           0.0190
Encrypt       1.00   15.0   14.3   1.64    6.46      76.5   1.00           0.225        5.27         1.29       n/a   2.13     5.93            2.24           0.0426
Decrypt       1.00   12.4   12.9   1.38    5.66      50.8   1.49           0.158        2.94         0.963      n/a   1.75     5.51            2.02           0.0312
RayTrace      1.00   22.7   17.1   2.07   16.8      100     1.49           0.642        7.97         1.85     17.0    3.78     9.70            1.25           0.0468
Earley        1.00    7.86   8.07  1.16    5.28      61.1   1.34           1.07         4.38         1.52       n/a   1.88     3.41            0.744          0.0459
Boyer         1.00   10.9   18.8   2.05    6.86      92.6   0.791          0.382        3.29         0.843      n/a   2.87     5.73            0.944          0.0697
RegExp        1.00   13.1   12.5   1.43   10.2         n/a  1.14           1.39        28.8          2.41     58.8   12.4      8.77            0.638          0.262
Splay         1.00   11.4    6.81  1.06    4.51      27.3   1.26           1.19         4.00         1.26      6.53   1.63     4.02            0.835          0.185
NavierStokes  1.00   19.5   20.8   1.74   10.0      123     1.32           0.326        5.87         1.59     14.4    2.20     8.54            2.16           0.121
Geomean       1.00   12.0   12.1   1.51    7.59      65.6   1.21           0.448        5.59         1.48     12.7    2.67     6.71            1.27           0.0628
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                          go-quickjs     go-quickjs  modernc.org/                    QuickJS                   v8go           v8go
Benchmark     Unit  Ekuma   goja     Sobek   moejs    Paserati  otto      (interpreter)  (JIT)       quickjs       BeastJS  QJS      (C)      go-spidermonkey  (interpreter)  (JIT)
Richards      ms      1.22     10.2    12.2     1.72    11.0       63.3      1.59           0.314       5.99          1.52     7.69     3.16    15.5             1.73           0.0522
DeltaBlue     ms      2.02     14.6    16.2     3.06    13.9      118        2.42           0.507      10.1           5.55    14.0      4.24    15.8             3.34           0.0383
Encrypt       ms      1.79     26.7    25.6     2.92    11.5      137        1.79           0.401       9.41          2.31      n/a     3.81    10.6             4.00           0.0760
Decrypt       ms     45.6     563     590      63.0    258       2316       67.8            7.19      134            43.9       n/a    79.8    251              91.8            1.42
RayTrace      ms     10.6     240     181      22.0    178       1062       15.8            6.81       84.5          19.6    180       40.1    103              13.3            0.497
Earley        ms      2.15     16.9    17.3     2.49    11.3      131        2.87           2.30        9.40          3.26      n/a     4.04     7.31            1.60           0.0985
Boyer         ms     37.8     412     713      77.7    260       3505       29.9           14.5       125            31.9       n/a   109      217              35.7            2.64
RegExp        ms     20.4     267     254      29.2    207           n/a    23.3           28.4       586            49.1   1197      252      178              13.0            5.34
Splay         µs    991     11253    6750    1046     4468      27012     1244           1184        3965          1251     6472     1619     3986             827            183
NavierStokes  ms     26.6     520     553      46.3    267       3285       35.3            8.70      156            42.4    383       58.5    228              57.7            3.24
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                        go-quickjs     go-quickjs  modernc.org/                   QuickJS                   v8go           v8go
Benchmark               Ekuma  goja     Sobek   moejs   Paserati  otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS     (C)      go-spidermonkey  (interpreter)  (JIT)
empty_loop              1.00      9.55    9.25   0.953    4.36    n/a   0.284          0.327        3.22         0.588      8.88   1.42     7.87            2.40           0.250
empty_down_loop         1.00     14.6    15.1    1.68    10.5     n/a   0.515          0.489        4.61         0.732      9.98   1.36     9.85            1.78           0.218
empty_down_loop2        1.00     16.2    22.1    1.62    10.8     n/a   1.25           0.380        5.18         1.22      12.0    1.78     8.79            2.41           0.192
empty_do_loop           1.00     20.9    25.0    2.11    13.5     n/a   1.25           0.862        7.64         1.16       9.61   2.28     6.78            1.94           0.251
date_now                1.00      4.28    4.12   0.968    2.59    n/a   1.40           1.80         2.27         1.12       7.70   0.530    3.28            0.614          0.569
date_parse              1.00      1.88    2.04   1.49      n/a    n/a   2.21           2.00         7.50         0.917      4.93   1.68     2.03            2.50           2.71
prop_read               1.00     17.0    16.3    1.59    18.5     n/a   1.19           0.279        5.56         1.29      16.0    4.55    15.9             2.54           2.33
prop_write              1.00     31.1    26.3    1.65    13.8     n/a   1.05           0.256        6.63         1.12      11.7    2.97    14.1             3.30           0.170
prop_update             1.00     25.0    39.5    2.54    16.3     n/a   0.567          0.375        8.36         2.29      23.7    2.84    16.9             5.10           0.177
prop_create             1.00      5.93    5.61   1.12     6.36    n/a   0.841          0.462        1.95         0.656      3.98   1.14     1.30            0.436          0.147
prop_clone              1.00     25.5    22.6    1.36     9.84    n/a   0.895          0.985       12.2          2.82      12.7    4.79    33.4             0.141          0.113
prop_delete             1.00      8.00    7.66   1.48    10.0     n/a   0.836          1.20         3.44         1.12       4.42   1.75    10.8             0.747          0.600
array_read              1.00     15.2    12.5    1.54     6.96    n/a   1.13           0.264        4.65         1.04      12.0    2.04     7.50            2.30           0.135
array_write             1.00     10.9    12.2    1.30    10.9     n/a   0.814          0.500        6.29         1.17      28.3    1.48    11.7             4.85           0.0839
array_update            1.00     20.6    20.9    3.04    12.8     n/a   0.580          0.422        6.29         2.86      48.8    3.22    27.3             5.77           0.156
array_prop_create       1.00     22.2    24.2    4.17     7.31    n/a   1.36           0.996        3.70         1.12       9.78   1.24     4.96            1.37           0.219
array_slice             1.00     44.6    49.4    3.31    15.2     n/a   2.95           3.79        23.1          1.42      32.6   12.1      1.65            0.110          0.0807
array_length_read       1.00     22.5    14.5    1.29     7.34    n/a   0.716          0.198        4.78         0.763      7.62   1.85     7.63            1.41           0.353
array_length_decr       1.00     17.8    19.7   17.7     19.1     n/a   1.45           1.50        12.2          3.41      12.2    3.29     9.97            4.78           2.55
array_hole_length_decr  1.00      9.12    9.43   3.40     5.90    n/a   0.448          0.362        5.36         2.92      11.6    3.42     3.84            1.35           1.11
array_push              1.00     15.7    22.4    1.17     5.58    n/a   0.545          0.176        2.30         0.703      5.49   1.17     6.25            0.863          0.112
array_pop               1.00     13.3    20.3    6.63    19.9     n/a   1.90           0.681       14.4          3.08      12.7    3.87     9.41            1.85           0.205
typed_array_read        1.00      9.71    7.94   1.63     6.53    n/a   0.923          0.122        2.98         1.11       6.84   1.44     9.47            1.99           0.246
typed_array_write       1.00     17.1    17.9    4.34    18.6     n/a   1.20           0.486        7.92         2.46      25.9    2.03    17.3             3.69           0.188
arguments_read          1.00     17.4    22.5    0.984   11.3     n/a   0.933          0.0816       5.41         0.689       n/a   1.44     5.03            0.901          0.201
arguments_strict_read   1.00     49.4    26.3    1.49    30.2     n/a   2.55           0.170        4.35         1.00        n/a   1.74     8.56            2.19           0.210
global_read             1.00     10.8    12.8    1.14     5.23    n/a   1.03           0.227        4.81         0.920      6.02   1.69     9.04            1.45           0.0764
global_write            1.00     33.9    36.0    2.61    17.5     n/a   0.826          0.913       11.8          1.50      30.7    4.78    29.7             2.60           0.120
global_write_strict     1.00     41.6    47.2    2.05    15.2     n/a   0.835          0.774        7.07         0.801     17.9    1.78    16.2             2.50           0.115
local_destruct          1.00      9.78    9.65   1.42    22.3     n/a   1.22           0.911        6.28         1.39      38.8    2.02    44.5             2.06           0.0715
global_destruct         1.00     11.2    11.1    1.06    20.3     n/a   0.959          0.927        4.75         1.11      17.0    2.47    44.6             2.15           0.149
global_destruct_strict  1.00     11.5     9.50   0.656   23.9     n/a   0.586          0.741        3.00         0.737      7.39   1.08    22.3             1.16           0.0893
global_func_call        1.00      8.57    9.96   2.41     9.54    n/a   0.635          0.117        7.42         1.09       7.83   1.92     8.09            1.96           0.0142
func_call               1.00     10.8     9.86   2.72    12.9     n/a   0.741          1.29        11.7          1.24       9.56  11.7     12.0             3.57           0.0204
func_closure_call       1.00     10.6    12.1    3.20    11.3     n/a   4.26           1.12         8.72         1.60       9.26   2.61    10.5             2.63           0.421
int_arith               1.00     29.3    39.4    4.91    11.7     n/a   0.680          0.279        5.23         1.03      10.3    1.97     8.52            1.99           0.294
float_arith             1.00     19.5    26.9    1.77     7.18    n/a   1.15           0.291        6.42         1.03       9.44   2.03     8.57            3.02           0.110
map_set_string          1.00      3.61    3.88   0.742    4.85    n/a   0.952          0.748        2.81         1.03       4.09   1.03     3.27            0.459          0.187
map_set_int             1.00      6.48    3.68   0.517    2.88    n/a   0.639          0.744        1.98         0.636     36.8    0.592    2.43            0.437          0.111
map_set_bigint          1.00      3.62    5.36   2.29      n/a    n/a   0.852          0.563        2.55         0.875     70.9    0.707    4.59            1.03           0.457
map_delete              1.00      2.67    3.99   0.731    4.86    n/a   0.984          1.47         4.82         2.24        n/a   0.834    4.32            0.339          0.120
weak_map_set            1.00   2130     948     28.0      3.33    n/a   1.06           1.44         1.97         0.875       n/a   0.701    3.19            0.624          0.289
weak_map_delete         1.00     29.6    25.8    1.24     4.78    n/a   1.50           1.25         1.83         0.493       n/a   0.737    2.37            0.370          0.148
array_for               1.00     13.8    13.0    1.53     6.67    n/a   0.656          0.227        4.39         0.729      7.39   1.64     8.31            2.38           0.200
array_for_in            1.00     19.9    18.9    2.36    12.1     n/a   0.519          0.478        6.22         1.80       9.94   2.68     4.87            1.04           0.754
array_for_of            1.00      9.65    8.63   1.08     6.62    n/a   0.506          0.397        6.93         1.34      11.5    3.12    83.1             3.83           0.474
math_min                1.00     10.0     9.25   2.05     8.79    n/a   2.45           0.0954       5.41         1.22       6.85   1.17     9.41            1.38           0.0212
regexp_ascii            1.00      5.95    3.93   0.630    1.41    n/a   0.322          0.312        0.735        0.413      4.20   0.587    1.32            0.169          0.138
regexp_utf16            1.00      6.47    6.53   2.13     3.12    n/a   0.862          0.777        1.99         1.06      13.7    2.71     2.40            0.273          0.226
regexp_replace          1.00      7.46    7.45   2.72     4.33    n/a   1.16           0.936        3.27         1.98      46.1    5.45    16.7             0.627          0.549
string_length           1.00     24.5    26.2    1.19     7.47    n/a   0.486          0.162        4.27         0.561      5.77   1.38     5.81            1.33           1.77
string_build1           1.00     13.9    13.4    6.79    21.2     n/a   2.89           3.28         6.25         1.68      18.5    2.64     7.50            1.70           0.416
string_build1x          1.00      9.06   10.0    3.72    16.9     n/a   4.71           2.34         5.27         1.82      18.8    2.56     6.23            1.70           0.352
string_build2c          1.00     13.1    48.7    6.53    40.2     n/a   2.21           2.33         6.12         1.30      16.8    1.99     7.00            1.68           0.459
string_build2           1.00     12.2    11.4    5.18    23.6     n/a   5.40           2.25         8.83         1.39      15.7    5.27     5.73            1.20           0.370
string_build3           1.00      8.71   10.6    3.15    24.4     n/a   5.19           3.72         7.25         4.34      11.3    2.60     4.68            1.17           0.333
string_build4           1.00      1.47    1.45   0.615    3.90    n/a   0.567          0.258        1.49         0.748      2.67   0.907    1.35            0.287          0.0556
string_build_large1     1.00     10.3    11.5    4.30   950       n/a   2.42           3.15        12.4          1.24     207      5.57     9.30            1.38           0.818
string_build_large2     1.00     11.0    13.1    2.77   970       n/a   3.23           2.90         8.04         4.11     169      5.34     6.02            1.84           1.48
string_concat           1.00      6.97    7.30   7.21     8.13    n/a   7.34           7.18         4.49         2.43      15.1    2.65    16.9             1.01           0.790
string_array_join       1.00      6.41    6.36   2.14     3.13    n/a   3.46           3.45         3.40         1.28       7.06   2.43     2.03            2.95           1.45
string_template         1.00      5.99    5.79  10.7     13.2     n/a   3.04           4.32         5.96         2.36      23.2    2.88     7.94            2.01           1.56
int_to_string           1.00      6.08    6.15   2.18     5.79    n/a   2.14           1.65         4.63         1.86       8.29   1.77     3.20            1.03           0.288
int_toString            1.00      9.61    8.15   2.23     5.92    n/a   1.70           1.39         6.35         1.59       8.43   1.96     8.00            1.03           0.353
float_to_string         1.00      3.48    3.83   1.86     1.79    n/a   1.37           1.19         4.86         1.08       6.60   2.96     2.96            1.14           0.00238
float_toString          1.00      3.30    3.28   1.83     2.23    n/a   1.23           0.959        5.49         1.03       7.15   2.95     4.53            0.949          0.646
float_toFixed           1.00      7.74    7.72   2.14     2.25    n/a   1.03           0.927        2.48         0.963      3.48   0.981    3.46            1.19           0.887
float_toPrecision       1.00      3.02    3.00   7.92     2.72    n/a   1.13           0.811        2.64         1.36       3.60   1.08     3.43            1.44           0.643
float_toExponential     1.00      2.96    2.97   8.20     3.01    n/a   1.18           0.918        2.83         1.19       3.80   1.15     3.55            0.926          0.653
string_to_int           1.00     11.6    12.2    5.21     5.78    n/a   1.53           0.146       12.8          5.09      17.2    7.99     6.32            1.50           0.368
string_to_float         1.00     11.9    18.7    4.43     6.00    n/a   2.81           0.291       14.4          8.61      22.3    7.18    10.3             3.01           2.30
bigint32_arith          1.00     23.7    24.1   14.6     22.2     n/a   1.09           0.177        8.25         4.09      15.6    6.58    27.3             2.52           0.347
bigint64_arith          1.00     10.5    10.5    6.13     9.65    n/a   0.417          0.0898       4.73         2.45       9.64   1.58     5.77            1.27           1.15
bigint256_arith         1.00      3.79    4.11   2.21     3.42    n/a   1.60           1.31         3.64         2.34       6.06   2.21     3.95            0.704          0.406
Geomean                 1.00     11.5    11.9    2.33     9.43    n/a   1.18           0.663        5.02         1.35      12.0    2.10     7.18            1.34           0.266
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                     go-quickjs     go-quickjs  modernc.org/                     QuickJS                   v8go           v8go
Benchmark               Unit  Ekuma   goja       Sobek     moejs    Paserati   otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS       (C)      go-spidermonkey  (interpreter)  (JIT)
empty_loop              ns      5.11      48.8      47.3      4.87      22.3   n/a      1.45           1.67       16.5           3.01     45.4      7.24     40.2            12.3           1.28
empty_down_loop         ns      4.17      60.7      63.0      7.01      43.7   n/a      2.15           2.04       19.2           3.05     41.6      5.68     41.0             7.39          0.908
empty_down_loop2        ns      4.47      72.5      98.6      7.24      48.2   n/a      5.58           1.70       23.1           5.45     53.5      7.95     39.3            10.8           0.858
empty_do_loop           ns      2.62      54.7      65.4      5.52      35.3   n/a      3.28           2.25       20.0           3.04     25.1      5.96     17.7             5.08          0.656
date_now                ns     51.1      218       211       49.4      132     n/a     71.4           92.2       116            57.0     393       27.1     168              31.3          29.1
date_parse              µs      2.16       4.06      4.40     3.22        n/a  n/a      4.77           4.32       16.2           1.98     10.7      3.64      4.39            5.40          5.84
prop_read               ns     13.8      235       226       22.0      255     n/a     16.5            3.86       77.0          17.8     222       63.0     220              35.2          32.3
prop_write              ns      9.27     288       244       15.3      128     n/a      9.70           2.37       61.4          10.4     108       27.5     131              30.6           1.57
prop_update             ns     17.0      426       673       43.3      277     n/a      9.66           6.39      142            39.0     403       48.5     288              86.9           3.02
prop_create             ns    827       4907      4640      924       5261     n/a    695            382        1616           543      3291      943      1078             361           121
prop_clone              ns    204       5199      4598      277       2004     n/a    182            201        2494           575      2580      976      6806              28.8          23.1
prop_delete             ns    979       7831      7503     1450       9825     n/a    818           1172        3364          1093      4332     1717     10526             731           588
array_read              ns     49.5      753       618       76.2      345     n/a     55.9           13.1       230            51.5     596      101       371             114             6.67
array_write             ns     24.0      262       294       31.1      262     n/a     19.5           12.0       151            27.9     678       35.6     280             116             2.01
array_update            ns     30.7      635       642       93.5      393     n/a     17.8           13.0       194            88.0    1499       99.0     839             177             4.80
array_prop_create       µs     12.6      280       306       52.6       92.3   n/a     17.2           12.6        46.8          14.1     123       15.6      62.6            17.2           2.77
array_slice             µs      1.25      55.7      61.8      4.13      19.0   n/a      3.68           4.74       28.9           1.77     40.7     15.2       2.06            0.137         0.101
array_length_read       ns     16.0      360       232       20.6      117     n/a     11.4            3.16       76.3          12.2     122       29.6     122              22.5           5.64
array_length_decr       µs      8.79     156       174      156        168     n/a     12.7           13.2       107            30.0     107       28.9      87.7            42.1          22.4
array_hole_length_decr  µs     23.1      211       218       78.6      136     n/a     10.4            8.37      124            67.5     268       79.1      88.6            31.2          25.6
array_push              µs     17.9      280       401       21.0       99.9   n/a      9.75           3.16       41.2          12.6      98.3     20.9     112              15.4           2.00
array_pop               µs      8.29     110       169       55.0      165     n/a     15.8            5.65      119            25.6     105       32.1      78.1            15.3           1.70
typed_array_read        ns     72.5      704       576      118        474     n/a     66.9            8.86      216            80.1     496      104       687             144            17.9
typed_array_write       ns     32.6      556       585      142        607     n/a     39.1           15.8       258            80.3     843       66.1     566             120             6.13
arguments_read          ns    316       5496      7127      311       3569     n/a    295             25.8      1709           218          n/a   456      1590             285            63.7
arguments_strict_read   ns    219      10812      5769      327       6616     n/a    558             37.2       952           220          n/a   380      1874             480            46.0
global_read             ns     20.3      219       260       23.1      106     n/a     20.9            4.62       97.7          18.7     122       34.3     184              29.5           1.55
global_write            ns      8.88     301       320       23.1      156     n/a      7.34           8.11      105            13.3     272       42.5     264              23.1           1.07
global_write_strict     ns      9.57     398       452       19.6      145     n/a      7.99           7.40       67.7           7.66    171       17.0     155              23.9           1.10
local_destruct          ns    108       1054      1040      153       2400     n/a    131             98.2       677           150      4185      218      4794             223             7.71
global_destruct         ns    116       1307      1289      123       2369     n/a    112            108         553           129      1975      288      5201             250            17.4
global_destruct_strict  ns    206       2376      1955      135       4918     n/a    120            152         618           152      1520      222      4585             240            18.4
global_func_call        ns     38.3      328       382       92.2      365     n/a     24.3            4.48      284            41.9     300       73.5     310              75.1           0.543
func_call               ns     26.3      282       259       71.5      338     n/a     19.4           33.8       308            32.6     251      308       315              93.6           0.536
func_closure_call       ns     25.5      271       309       81.8      289     n/a    109             28.5       223            40.8     237       66.7     268              67.1          10.8
int_arith               µs      5.96     175       235       29.3       69.8   n/a      4.05           1.66       31.2           6.16     61.5     11.7      50.8            11.9           1.75
float_arith             µs      7.47     145       201       13.2       53.6   n/a      8.58           2.17       47.9           7.71     70.5     15.2      64.0            22.6           0.819
map_set_string          µs    149        540       580      111        725     n/a    142            112         420           154       611      153       488              68.6          27.9
map_set_int             µs    158       1022       580       81.5      454     n/a    101            117         312           100      5799       93.4     383              68.9          17.6
map_set_bigint          µs    145        523       774      331           n/a  n/a    123             81.4       368           127     10258      102       664             149            66.1
map_delete              µs    228        609       910      167       1109     n/a    224            336        1098           510          n/a   190       986              77.4          27.5
weak_map_set            µs     75.9   161594     71902     2124        252     n/a     80.5          109         149            66.4        n/a    53.2     242              47.3          21.9
weak_map_delete         µs    249       7350      6400      307       1187     n/a    372            312         454           122          n/a   183       588              92.1          36.9
array_for               ns    698       9652      9048     1068       4661     n/a    458            158        3063           510      5159     1146      5806            1661           140
array_for_in            µs      1.67      33.2      31.6      3.94      20.2   n/a      0.867          0.798      10.4           3.01     16.6      4.49      8.14            1.74          1.26
array_for_of            ns    910       8782      7852      986       6028     n/a    460            361        6311          1218     10500     2842     75661            3487           431
math_min                µs     16.5      165       153       33.8      145     n/a     40.4            1.57       89.4          20.2     113       19.3     155              22.9           0.351
regexp_ascii            µs    406       2419      1596      256        573     n/a    131            127         299           168      1708      239       536              68.6          56.1
regexp_utf16            µs    186       1204      1214      395        581     n/a    160            144         370           198      2544      504       447              50.7          42.0
regexp_replace          µs    142       1063      1061      387        617     n/a    166            133         466           282      6563      776      2385              89.2          78.2
string_length           ns     20.8      510       546       24.8      156     n/a     10.1            3.38       89.0          11.7     120       28.6     121              27.8          36.8
string_build1           µs      8.05     112       108       54.7      171     n/a     23.3           26.4        50.3          13.5     149       21.2      60.4            13.7           3.35
string_build1x          µs      9.13      82.8      91.4     34.0      154     n/a     43.0           21.4        48.1          16.6     172       23.4      56.9            15.6           3.22
string_build2c          µs      7.88     103       384       51.4      317     n/a     17.4           18.4        48.2          10.2     132       15.6      55.2            13.2           3.62
string_build2           µs     10.3      126       117       53.4      243     n/a     55.6           23.2        90.9          14.3     162       54.3      59.0            12.4           3.81
string_build3           µs     10.8       94.2     115       34.1      264     n/a     56.1           40.2        78.3          46.9     122       28.1      50.6            12.6           3.60
string_build4           µs     60.6       89.2      88.0     37.2      236     n/a     34.4           15.6        90.5          45.3     162       54.9      81.8            17.4           3.37
string_build_large1     µs    183       1875      2095      786     173616     n/a    441            575        2272           226     37770     1017      1699             252           149
string_build_large2     µs    204       2246      2681      565     197931     n/a    659            592        1642           839     34498     1091      1229             376           303
string_concat           ns    248       1730      1811     1788       2016     n/a   1822           1781        1114           603      3758      656      4205             252           196
string_array_join       ns    258       1652      1640      552        808     n/a    892            889         878           329      1821      626       522             760           375
string_template         ns    130        776       749     1388       1703     n/a    393            560         771           306      3001      373      1028             260           201
int_to_string           ns     37.0      225       228       80.8      214     n/a     79.3           61.2       172            68.8     307       65.6     118              38.2          10.7
int_toString            ns     46.4      446       378      103        275     n/a     79.0           64.8       295            73.8     392       91.0     371              47.7          16.4
float_to_string         ns    140        488       537      261        250     n/a    192            167         682           151       926      415       416             160             0.334
float_toString          ns    145        480       476      266        324     n/a    179            140         798           150      1039      430       659             138            93.9
float_toFixed           ns    205       1585      1582      438        461     n/a    210            190         508           197       713      201       708             244           182
float_toPrecision       ns    212        640       636     1678        577     n/a    239            172         558           288       763      228       726             305           136
float_toExponential     ns    200        592       594     1643        602     n/a    237            184         567           239       762      230       712             186           131
string_to_int           ns      9.74     113       119       50.8       56.3   n/a     14.9            1.42      124            49.6     167       77.8      61.6            14.7           3.58
string_to_float         ns     12.6      150       236       56.0       75.7   n/a     35.4            3.67      182           109       282       90.6     130              37.9          29.0
bigint32_arith          µs      7.89     187       190      115        175     n/a      8.59           1.40       65.1          32.2     123       51.9     215              19.9           2.74
bigint64_arith          µs     17.7      185       185      108        171     n/a      7.38           1.59       83.6          43.4     170       27.9     102              22.4          20.4
bigint256_arith         µs     55.9      212       230      123        191     n/a     89.2           73.0       203           131       339      123       221              39.3          22.7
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
| date | 2026-12-18T22:15:42+09:00 | 2026-12-18T22:20:40+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.6.0-alpha.0.20261218130000-11d6c4507170 | v0.6.0-alpha.0.20261218130000-11d6c4507170 |
| github.com/dop251/goja | v0.0.0-20261203221755-2444fb574d84 | v0.0.0-20261203221755-2444fb574d84 |
| github.com/grafana/sobek | v0.0.0-20261125131616-0e687e3d4abf | v0.0.0-20261125131616-0e687e3d4abf |
| github.com/MoeForge/moejs | v0.1.1 | v0.1.1 |
| github.com/nooga/paserati | v0.10.1 | v0.10.1 |
| github.com/robertkrimen/otto | v0.5.1 | v0.5.1 |
| github.com/go-quickjs/go-quickjs | v0.46.0 | v0.46.0 |
| modernc.org/quickjs | v0.28.0 | v0.28.0 |
| github.com/liustack/beastjs | v0.36.0 | v0.36.0 |
| github.com/fastschema/qjs | v0.0.6 | v0.0.6 |
| github.com/bellard/quickjs | v0.0.0-20260604125329-3d5e064e9dd6 | v0.0.0-20260604125329-3d5e064e9dd6 |
| github.com/goccy/go-spidermonkey | v0.5.0 | v0.5.0 |
| github.com/tommie/v8go | v0.45.0 | v0.45.0 |
| rounds | 1 | 1 |
| benchtime | 1s | 200ms |
| load-start | 5.88 4.86 4.47 | 12.09 8.37 6.06 |
| load-end | 12.09 8.37 6.06 | 8.08 9.75 8.01 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
